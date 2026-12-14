// Package fetch is the built-in BitTorrent v2 back end.
//
// It downloads a torrent (by magnet link, which may carry a v1, v2 or
// hybrid infohash) into a quarantine directory. It makes no trust
// decisions: the caller re-hashes every file against a verified OMS bundle
// before anything leaves quarantine.
package fetch

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
	"golang.org/x/time/rate"
)

// Options control a fetch.
type Options struct {
	Quarantine string // download directory; created if missing
	NoUpload   bool   // do not upload while downloading
	Progress   func(done, total int64)
	Poll       time.Duration // progress interval; default 1s
	Peers      []string      // extra peers to dial directly, "host:port"
	Offline    bool          // no DHT or trackers; only Peers (used by tests and LANs)
	MaxBytes   int64         // if set, refuse a torrent larger than this before downloading
	MaxRate    int64         // if set, download no faster than this, in bytes a second
	// Report, if set, is told of bad data: peers banned for sending it, and
	// pieces that failed their hash. The library stops using such peers, and
	// suspends a web seed, by itself.
	Report func(what string)
	// MetadataTimeout, if set, gives up on a magnet link when no peer has
	// sent the file list in this long.
	MetadataTimeout time.Duration
}

// Result describes a finished download.
type Result struct {
	Name    string // torrent name: the file, or the top directory, inside Quarantine
	Dir     string // absolute path of the downloaded content
	Size    int64
	Sources []Source // who served the bytes, most first
}

// Source is one peer or web seed and the useful bytes it delivered,
// counted per received chunk.
type Source struct {
	Kind    string `json:"kind"`    // "peer" or "webseed"
	Address string `json:"address"` // peer IP:port, or web seed host
	Bytes   int64  `json:"bytes"`
}

// Magnet downloads the torrent behind a magnet URI into opts.Quarantine.
// The file list (info dictionary) must come from a peer first, so a magnet
// link with no reachable peers stalls even if it lists web seeds. Use
// TorrentFile when a .torrent is available.
func Magnet(ctx context.Context, uri string, opts Options) (*Result, error) {
	return run(ctx, opts, func(cl *torrent.Client) (*torrent.Torrent, error) {
		t, err := cl.AddMagnet(uri)
		if err != nil {
			return nil, fmt.Errorf("add magnet: %w", err)
		}
		return t, nil
	})
}

// TorrentFile downloads the torrent described by a .torrent file. It
// carries the file list and web seeds, so it can complete from web seeds
// alone when no peer is reachable.
func TorrentFile(ctx context.Context, path string, opts Options) (*Result, error) {
	mi, err := metainfo.LoadFromFile(path)
	if err != nil {
		return nil, fmt.Errorf("load torrent: %w", err)
	}
	return run(ctx, opts, func(cl *torrent.Client) (*torrent.Torrent, error) {
		t, err := cl.AddTorrent(mi)
		if err != nil {
			return nil, fmt.Errorf("add torrent: %w", err)
		}
		return t, nil
	})
}

// WebSeedHosts lists the distinct HTTPS hosts of a .torrent's web seeds.
func WebSeedHosts(path string) ([]string, error) {
	mi, err := metainfo.LoadFromFile(path)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var hosts []string
	for _, ws := range mi.UrlList {
		u, err := url.Parse(ws)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || seen[u.Hostname()] {
			continue
		}
		seen[u.Hostname()] = true
		hosts = append(hosts, u.Hostname())
	}
	return hosts, nil
}

func run(ctx context.Context, opts Options, add func(*torrent.Client) (*torrent.Torrent, error)) (*Result, error) {
	if opts.Quarantine == "" {
		return nil, fmt.Errorf("quarantine directory required")
	}
	if err := os.MkdirAll(opts.Quarantine, 0o700); err != nil {
		return nil, err
	}
	poll := opts.Poll
	if poll == 0 {
		poll = time.Second
	}

	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = opts.Quarantine
	cfg.NoUpload = opts.NoUpload
	cfg.Seed = false
	cfg.ListenPort = 0 // pick a free port
	if opts.MaxRate > 0 {
		cfg.DownloadRateLimiter = rate.NewLimiter(rate.Limit(opts.MaxRate), 0)
	}
	if opts.Offline {
		cfg.NoDHT = true
		cfg.DisableTrackers = true
		cfg.DisablePEX = true
	}
	tally := newSourceTally()
	cfg.Callbacks.ReceivedUsefulData = append(cfg.Callbacks.ReceivedUsefulData, tally.record)
	// Plain read/write file I/O, not memory-mapped. With mmap, every
	// downloaded page stays mapped into the process (an 8 GB model showed
	// 3.8 GB RSS), and a file truncated by another process while mapped
	// crashes the client with SIGBUS instead of returning an error.
	// Quarantine files are exactly what other local processes might touch.
	st := storage.NewFileOpts(storage.NewFileClientOpts{
		ClientBaseDir: opts.Quarantine,
		DisableMmap:   true,
	})
	defer st.Close() // deferred first, so it runs after cl.Close
	cfg.DefaultStorage = st
	cl, err := torrent.NewClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("start torrent client: %w", err)
	}
	defer cl.Close()

	t, err := add(cl)
	if err != nil {
		return nil, err
	}
	var peers []torrent.PeerInfo
	for _, p := range opts.Peers {
		addr, err := net.ResolveTCPAddr("tcp", p)
		if err != nil {
			return nil, fmt.Errorf("peer %q: %w", p, err)
		}
		peers = append(peers, torrent.PeerInfo{Addr: addr, Source: torrent.PeerSourceDirect})
	}
	t.AddPeers(peers)
	var noMetadata <-chan time.Time // nil: wait as long as ctx does
	if opts.MetadataTimeout > 0 {
		noMetadata = time.After(opts.MetadataTimeout)
	}
	select {
	case <-t.GotInfo():
	case <-noMetadata:
		return nil, fmt.Errorf("no peer sent the file list within %s; a magnet link doesn't carry it, so web seeds can't be used without the .torrent file", opts.MetadataTimeout)
	case <-ctx.Done():
		return nil, fmt.Errorf("waiting for metadata: %w", ctx.Err())
	}
	total := t.Length()
	if opts.MaxBytes > 0 && total > opts.MaxBytes {
		return nil, fmt.Errorf("torrent holds %d bytes, more than the %d expected", total, opts.MaxBytes)
	}
	bad := badData{report: opts.Report, seen: map[string]bool{}}
	defer bad.check(cl, t)
	t.DownloadAll()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		done := t.BytesCompleted()
		if opts.Progress != nil {
			opts.Progress(done, total)
		}
		bad.check(cl, t)
		if done >= total {
			break
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	// The file storage writes "<name>.part" and renames each file once it
	// is complete, after the byte count already reads complete. Wait for
	// the final names, or the caller would hash a directory of .part files.
	if err := waitForFinalFiles(ctx, opts.Quarantine, t, poll); err != nil {
		return nil, err
	}
	dir, err := filepath.Abs(filepath.Join(opts.Quarantine, t.Name()))
	if err != nil {
		return nil, err
	}
	return &Result{Name: t.Name(), Dir: dir, Size: total, Sources: tally.sources()}, nil
}

// badData passes on each banned peer once, and the count of failed pieces
// when it grows.
type badData struct {
	report func(string)
	seen   map[string]bool
	pieces int64
}

func (b *badData) check(cl *torrent.Client, t *torrent.Torrent) {
	if b.report == nil {
		return
	}
	for _, ip := range cl.BadPeerIPs() {
		if !b.seen[ip] {
			b.seen[ip] = true
			if a, err := netip.ParseAddr(ip); err == nil {
				ip = a.Unmap().String()
			}
			b.report("banned peer " + ip + ": it sent data that failed its hash")
		}
	}
	stats := t.Stats()
	if n := stats.PiecesDirtiedBad.Int64(); n > b.pieces {
		b.pieces = n
		b.report(fmt.Sprintf("%d pieces failed their hash", n))
	}
}

// sourceTally counts the useful bytes each peer and web seed delivered,
// chunk by chunk, from the client's ReceivedUsefulData callback.
type sourceTally struct {
	mu  sync.Mutex
	sum map[[2]string]int64
}

func newSourceTally() *sourceTally { return &sourceTally{sum: map[[2]string]int64{}} }

func (s *sourceTally) record(ev torrent.ReceivedUsefulDataEvent) {
	if ev.Message == nil {
		return
	}
	var key [2]string
	switch src := ev.Source.(type) {
	case *torrent.PeerConn:
		key = [2]string{"peer", src.RemoteAddr.String()}
	case *torrent.WebSeed:
		key = [2]string{"webseed", webSeedHost(src)}
	default:
		key = [2]string{"other", fmt.Sprint(src)}
	}
	s.mu.Lock()
	s.sum[key] += int64(len(ev.Message.Piece))
	s.mu.Unlock()
}

func (s *sourceTally) sources() []Source {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Source, 0, len(s.sum))
	for k, b := range s.sum {
		out = append(out, Source{Kind: k[0], Address: k[1], Bytes: b})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		return out[i].Address < out[j].Address
	})
	return out
}

// webSeedHost gets the host from a web seed. The library exposes the URL
// only through String(), as `webseed "<url>"`.
func webSeedHost(ws *torrent.WebSeed) string {
	s := strings.TrimPrefix(ws.String(), "webseed ")
	if u, err := strconv.Unquote(s); err == nil {
		s = u
	}
	if u, err := url.Parse(s); err == nil && u.Host != "" {
		return u.Host
	}
	return s
}

func waitForFinalFiles(ctx context.Context, root string, t *torrent.Torrent, poll time.Duration) error {
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		pending := 0
		for _, f := range t.Files() {
			p := filepath.Join(root, filepath.FromSlash(f.Path()))
			st, err := os.Stat(p)
			if err != nil || st.Size() != f.Length() {
				pending++
				continue
			}
			if _, err := os.Stat(p + ".part"); err == nil {
				pending++
			}
		}
		if pending == 0 {
			return nil
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return fmt.Errorf("waiting for %d file(s) to be finalized: %w", pending, ctx.Err())
		}
	}
}
