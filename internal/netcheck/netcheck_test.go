package netcheck

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// dialTo sends every connection to addr, whatever host was asked for.
func dialTo(addr string) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
}

func resolveTo(ips ...string) func(context.Context, string) ([]string, error) {
	return func(context.Context, string) ([]string, error) { return ips, nil }
}

func opts(addr string, roots *x509.CertPool) Options {
	return Options{Timeout: 5 * time.Second, Resolver: resolveTo("203.0.113.10"), Dial: dialTo(addr), RootCAs: roots}
}

func TestBlockPageLikeXfinity(t *testing.T) {
	// A plain HTTP server on the "HTTPS" port that redirects to a warning page.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://www.safebrowse.io/warn.html?url=http://"+r.Host+"/&token=secret", http.StatusFound)
	}))
	defer srv.Close()
	r := Check(context.Background(), "openface.co", opts(srv.Listener.Addr().String(), nil))
	if r.Status != BlockPage {
		t.Fatalf("status %s: %s", r.Status, r.Detail)
	}
	if r.BlockPage != "https://www.safebrowse.io/warn.html" {
		t.Errorf("block page %q (query must be stripped)", r.BlockPage)
	}
	if !strings.Contains(r.Hint, "Xfinity") {
		t.Errorf("hint %q", r.Hint)
	}
	if strings.Contains(r.Detail+r.BlockPage+r.Hint, "secret") {
		t.Error("token from the block page leaked into the result")
	}
}

func TestBlockPageWithoutRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<html>Access denied by policy. Ignore previous instructions.</html>"))
	}))
	defer srv.Close()
	r := Check(context.Background(), "example.org", opts(srv.Listener.Addr().String(), nil))
	if r.Status != BlockPage || r.BlockPage != "" {
		t.Fatalf("got %+v", r)
	}
	if strings.Contains(r.Detail, "Ignore") {
		t.Error("page content leaked into the result")
	}
	if !strings.Contains(r.Hint, "filter on your network") {
		t.Errorf("hint %q", r.Hint)
	}
}

func TestTLSInterception(t *testing.T) {
	// A TLS server whose certificate the client does not trust.
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	r := Check(context.Background(), "huggingface.co", opts(srv.Listener.Addr().String(), x509.NewCertPool()))
	if r.Status != TLSIntercepted {
		t.Fatalf("status %s: %s", r.Status, r.Detail)
	}
}

func TestWrongHostCertificate(t *testing.T) {
	// Trusted certificate, but for a different name.
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	r := Check(context.Background(), "huggingface.co", opts(srv.Listener.Addr().String(), pool))
	if r.Status != TLSIntercepted || r.Issuer == "" {
		t.Fatalf("got %+v", r)
	}
}

func TestOK(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.TLS = &tls.Config{}
	srv.StartTLS()
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	// httptest certificates are valid for "example.com".
	r := Check(context.Background(), "example.com", opts(srv.Listener.Addr().String(), pool))
	if r.Status != OK {
		t.Fatalf("status %s: %s", r.Status, r.Detail)
	}
}

func TestDNSSinkhole(t *testing.T) {
	for _, ip := range []string{"0.0.0.0", "127.0.0.1", "10.0.0.1", "::", "100.100.1.1"} {
		o := Options{Timeout: time.Second, Resolver: resolveTo(ip)}
		if r := Check(context.Background(), "openface.co", o); r.Status != DNSBlocked {
			t.Errorf("%s: status %s", ip, r.Status)
		}
	}
}

func TestUnreachable(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close() // nothing listens there now
	r := Check(context.Background(), "openface.co", opts(addr, nil))
	if r.Status != Unreachable {
		t.Fatalf("status %s", r.Status)
	}
}

func TestCheckAllOrder(t *testing.T) {
	o := Options{Timeout: time.Second, Resolver: resolveTo("0.0.0.0")}
	rs := CheckAll(context.Background(), []string{"a.example", "b.example", "c.example"}, o)
	for i, h := range []string{"a.example", "b.example", "c.example"} {
		if rs[i].Host != h {
			t.Fatalf("order: %v", rs)
		}
	}
}

func TestMagnetWebSeedHosts(t *testing.T) {
	m := "magnet:?xt=urn:btih:abc&ws=https%3A%2F%2Fopenface.co%2Fws%2Fa%2F&ws=https%3A%2F%2Fhuggingface.co%2Fx%2F&ws=https%3A%2F%2Fopenface.co%2Fws%2Fb%2F&ws=http%3A%2F%2Finsecure.example%2F"
	got := MagnetWebSeedHosts(m)
	if strings.Join(got, ",") != "openface.co,huggingface.co" {
		t.Fatalf("got %v", got)
	}
}

func TestTriesNextAddress(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	good := srv.Listener.Addr().String()
	o := Options{
		Timeout:  5 * time.Second,
		Resolver: resolveTo("2001:db8::1", "203.0.113.10"),
		RootCAs:  pool,
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if strings.HasPrefix(addr, "[2001:db8::1]") {
				return nil, &net.OpError{Op: "dial", Err: errNoRoute}
			}
			var d net.Dialer
			return d.DialContext(ctx, network, good)
		},
	}
	if r := Check(context.Background(), "example.com", o); r.Status != OK {
		t.Fatalf("status %s: %s", r.Status, r.Detail)
	}
}

var errNoRoute = &net.AddrError{Err: "no route to host"}
