// Package netcheck tells a client when something on the network path is
// blocking or intercepting the hosts it depends on (catalogs, web seeds,
// Sigstore, logs), so it can say so instead of failing with an opaque TLS
// or timeout error.
//
// It recognises four kinds of interference:
//
//   - block_page: the HTTPS port answers in plain HTTP, usually with a
//     redirect to a filter's warning page (for example an ISP "safe
//     browsing" service).
//   - tls_intercepted: a TLS handshake completes but the certificate is
//     not valid for the host, which is what a filtering proxy that
//     substitutes its own certificate looks like.
//   - dns_blocked: a public host resolves to a sinkhole address (0.0.0.0,
//     loopback, private or link-local).
//   - unreachable: DNS failure, refused or reset connection, or timeout.
//     This is not proof of blocking, but it is reported the same way.
//
// Integrity never depends on these hosts being reachable: every file is
// still verified against its signature bundle. The check exists so people
// know why a download is slow or failing and what to do about it.
//
// Nothing from a block page is passed on except the host and path of its
// redirect: the page content is untrusted and never reaches an agent.
package netcheck

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Status string

const (
	OK             Status = "ok"
	BlockPage      Status = "block_page"
	TLSIntercepted Status = "tls_intercepted"
	DNSBlocked     Status = "dns_blocked"
	Unreachable    Status = "unreachable"
)

// Blocked reports whether the status means the host can't be used.
func (s Status) Blocked() bool { return s != OK }

// Result is the outcome for one host. All fields are produced by this
// package; none are copied from network content except BlockPage's host
// and path.
type Result struct {
	Host      string   `json:"host"`
	Status    Status   `json:"status"`
	Detail    string   `json:"detail,omitempty"`
	BlockPage string   `json:"block_page,omitempty"` // scheme://host/path of the redirect target, query removed
	Issuer    string   `json:"issuer,omitempty"`     // certificate issuer seen during TLS interception
	Addresses []string `json:"addresses,omitempty"`
	Hint      string   `json:"hint,omitempty"`
}

// Options can replace the resolver and dialer (tests, proxies, Tor).
type Options struct {
	Port     int // default 443
	Timeout  time.Duration
	Resolver func(ctx context.Context, host string) ([]string, error)
	Dial     func(ctx context.Context, network, addr string) (net.Conn, error)
	RootCAs  *x509.CertPool // nil means the system roots
}

func (o *Options) defaults() {
	if o.Port == 0 {
		o.Port = 443
	}
	if o.Timeout == 0 {
		o.Timeout = 10 * time.Second
	}
	if o.Resolver == nil {
		o.Resolver = net.DefaultResolver.LookupHost
	}
	if o.Dial == nil {
		d := &net.Dialer{}
		o.Dial = d.DialContext
	}
}

// Check probes one host.
func Check(ctx context.Context, host string, opts Options) Result {
	opts.defaults()
	ctx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()
	r := Result{Host: host}

	addrs, err := opts.Resolver(ctx, host)
	if err != nil || len(addrs) == 0 {
		r.Status, r.Detail = Unreachable, fmt.Sprintf("DNS lookup failed: %v", err)
		return withHint(r)
	}
	r.Addresses = addrs
	if !isIPLiteral(host) {
		for _, a := range addrs {
			if ip, err := netip.ParseAddr(a); err == nil && sinkhole(ip) {
				r.Status = DNSBlocked
				r.Detail = fmt.Sprintf("%s resolves to %s, a sinkhole or non-public address", host, a)
				return withHint(r)
			}
		}
	}

	// Try each address in turn: the first is often IPv6, which may have no
	// route on this network.
	var conn net.Conn
	var target string
	var dialErrs []string
	for _, a := range addrs {
		target = net.JoinHostPort(a, strconv.Itoa(opts.Port))
		c, err := opts.Dial(ctx, "tcp", target)
		if err == nil {
			conn = c
			break
		}
		dialErrs = append(dialErrs, fmt.Sprintf("%s: %v", target, err))
	}
	if conn == nil {
		r.Status, r.Detail = Unreachable, "could not connect: "+strings.Join(dialErrs, "; ")
		return withHint(r)
	}
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	tc := tls.Client(conn, &tls.Config{ServerName: host, RootCAs: opts.RootCAs, MinVersion: tls.VersionTLS12})
	err = tc.HandshakeContext(ctx)
	tc.Close()
	if err == nil {
		r.Status = OK
		return r
	}

	var rec tls.RecordHeaderError
	var unknownCA x509.UnknownAuthorityError
	var badHost x509.HostnameError
	var invalid x509.CertificateInvalidError
	switch {
	case errors.As(err, &rec):
		// The "TLS" port spoke something else. Ask it in plain HTTP what
		// it is, to find the block page.
		r.Status = BlockPage
		r.Detail = "the HTTPS port answered without TLS; something on the network path is intercepting the connection"
		if loc, ok := plainRedirect(ctx, opts, target, host); ok {
			r.BlockPage = loc
			r.Detail += "; it redirects to " + loc
		}
	case errors.As(err, &unknownCA):
		r.Status, r.Detail = TLSIntercepted, "certificate is signed by an untrusted authority"
		if unknownCA.Cert != nil {
			r.Issuer = unknownCA.Cert.Issuer.String()
		}
	case errors.As(err, &badHost):
		r.Status, r.Detail = TLSIntercepted, "certificate is not valid for this host"
		if badHost.Certificate != nil {
			r.Issuer = badHost.Certificate.Issuer.String()
		}
	case errors.As(err, &invalid):
		r.Status, r.Detail = TLSIntercepted, "certificate is invalid: "+invalid.Error()
		if invalid.Cert != nil {
			r.Issuer = invalid.Cert.Issuer.String()
		}
	default:
		r.Status, r.Detail = Unreachable, "TLS handshake failed: "+err.Error()
	}
	return withHint(r)
}

// CheckAll probes hosts concurrently and returns results in input order.
func CheckAll(ctx context.Context, hosts []string, opts Options) []Result {
	out := make([]Result, len(hosts))
	done := make(chan struct{})
	for i, h := range hosts {
		go func() {
			out[i] = Check(ctx, h, opts)
			done <- struct{}{}
		}()
	}
	for range hosts {
		<-done
	}
	return out
}

// plainRedirect sends a plain HTTP request to the intercepted port and
// returns the redirect target, stripped of its query string.
func plainRedirect(ctx context.Context, opts Options, target, host string) (string, bool) {
	conn, err := opts.Dial(ctx, "tcp", target)
	if err != nil {
		return "", false
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: %s\r\nUser-Agent: llmnet-netcheck\r\nConnection: close\r\n\r\n", host)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return "", false
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if loc == "" {
		return "", false
	}
	u, err := url.Parse(loc)
	if err != nil || u.Host == "" {
		return "", false
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String(), true
}

func isIPLiteral(h string) bool {
	_, err := netip.ParseAddr(h)
	return err == nil
}

func sinkhole(ip netip.Addr) bool {
	return ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || ip.IsMulticast() ||
		netip.MustParsePrefix("100.64.0.0/10").Contains(ip)
}

// Known filters, matched on the block page's host. Advice only.
var knownFilters = []struct{ suffix, hint string }{
	{"safebrowse.io", "Xfinity Advanced Security is blocking this host. The account holder can allow it for a limited time in the Xfinity app, or turn Advanced Security off for this device."},
}

func withHint(r Result) Result {
	if r.BlockPage != "" {
		if u, err := url.Parse(r.BlockPage); err == nil {
			h := strings.ToLower(u.Hostname())
			for _, f := range knownFilters {
				if h == f.suffix || strings.HasSuffix(h, "."+f.suffix) {
					r.Hint = f.hint
					return r
				}
			}
		}
	}
	switch r.Status {
	case BlockPage:
		r.Hint = "A filter on your network (ISP, router or security software) is blocking this host. Check its settings or ask whoever manages the network."
	case TLSIntercepted:
		r.Hint = "Something is intercepting TLS to this host (a filtering proxy, antivirus or corporate firewall). Downloads stay safe because every file is verified, but this host can't be used."
	case DNSBlocked:
		r.Hint = "Your DNS resolver is blocking this host. Check your router, DNS filter or ISP settings."
	case Unreachable:
		r.Hint = "The host could not be reached. It may be down, or blocked on your network."
	}
	return r
}

// DefaultHosts are the services an llmnet client depends on.
var DefaultHosts = []string{
	"openface.co",        // OpenFace catalog and web seed
	"huggingface.co",     // upstream web seed
	"rekor.sigstore.dev", // Sigstore transparency log
	"fulcio.sigstore.dev",
	"tuf-repo-cdn.sigstore.dev", // Sigstore trust root
}

// MagnetWebSeedHosts returns the distinct HTTPS hosts of a magnet link's
// ws= web seeds.
func MagnetWebSeedHosts(magnet string) []string {
	u, err := url.Parse(magnet)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var hosts []string
	for _, ws := range u.Query()["ws"] {
		w, err := url.Parse(ws)
		if err != nil || w.Scheme != "https" || w.Hostname() == "" || seen[w.Hostname()] {
			continue
		}
		seen[w.Hostname()] = true
		hosts = append(hosts, w.Hostname())
	}
	return hosts
}
