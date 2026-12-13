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
	"os"
	"path/filepath"
	"time"

	"github.com/anacrolix/torrent"
)

// Options control a fetch.
type Options struct {
	Quarantine string // download directory; created if missing
	NoUpload   bool   // do not upload while downloading
	Progress   func(done, total int64)
	Poll       time.Duration // progress interval; default 1s
	Peers      []string      // extra peers to dial directly, "host:port"
	Offline    bool          // no DHT or trackers; only Peers (used by tests and LANs)
}

// Result describes a finished download.
type Result struct {
	Name string // torrent name: the file, or the top directory, inside Quarantine
	Dir  string // absolute path of the downloaded content
	Size int64
}

// Magnet downloads the torrent behind a magnet URI into opts.Quarantine.
func Magnet(ctx context.Context, uri string, opts Options) (*Result, error) {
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
	if opts.Offline {
		cfg.NoDHT = true
		cfg.DisableTrackers = true
		cfg.DisablePEX = true
	}
	cl, err := torrent.NewClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("start torrent client: %w", err)
	}
	defer cl.Close()

	t, err := cl.AddMagnet(uri)
	if err != nil {
		return nil, fmt.Errorf("add magnet: %w", err)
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
	select {
	case <-t.GotInfo():
	case <-ctx.Done():
		return nil, fmt.Errorf("waiting for metadata: %w", ctx.Err())
	}
	t.DownloadAll()
	total := t.Length()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		done := t.BytesCompleted()
		if opts.Progress != nil {
			opts.Progress(done, total)
		}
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
	return &Result{Name: t.Name(), Dir: dir, Size: total}, nil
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
