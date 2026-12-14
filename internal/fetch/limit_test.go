package fetch

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

// swarm seeds one random file of size bytes on localhost.
func swarm(t *testing.T, size int) (torrentFile, seeded, peer string) {
	t.Helper()
	src := t.TempDir()
	seeded = filepath.Join(src, "weights.safetensors")
	b := make([]byte, size)
	rand.Read(b)
	if err := os.WriteFile(seeded, b, 0o644); err != nil {
		t.Fatal(err)
	}
	info := metainfo.Info{PieceLength: 256 << 10}
	if err := info.BuildFromFilePath(seeded); err != nil {
		t.Fatal(err)
	}
	infoBytes, _ := bencode.Marshal(info)
	mi := &metainfo.MetaInfo{InfoBytes: infoBytes}
	torrentFile = filepath.Join(t.TempDir(), "m.torrent")
	f, err := os.Create(torrentFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := mi.Write(f); err != nil {
		t.Fatal(err)
	}
	f.Close()

	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = src
	cfg.Seed = true
	cfg.NoDHT = true
	cfg.DisableTrackers = true
	cfg.ListenPort = 0
	seeder, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { seeder.Close() })
	st, err := seeder.AddTorrent(mi)
	if err != nil {
		t.Fatal(err)
	}
	<-st.GotInfo()
	if err := st.VerifyData(); err != nil {
		t.Fatal(err)
	}
	return torrentFile, seeded, fmt.Sprintf("127.0.0.1:%d", seeder.LocalPort())
}

func TestMaxRate(t *testing.T) {
	tf, _, peer := swarm(t, 4<<20)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	start := time.Now()
	_, err := TorrentFile(ctx, tf, Options{Quarantine: t.TempDir(), NoUpload: true, Offline: true,
		Peers: []string{peer}, Poll: 50 * time.Millisecond, MaxRate: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	// 4 MiB at 1 MiB/s, less the first burst. Unlimited, it takes well under a second.
	if d := time.Since(start); d < 2*time.Second {
		t.Fatalf("took only %s", d)
	}
}

func TestBadPeerIsBannedAndReported(t *testing.T) {
	tf, seeded, peer := swarm(t, 1<<20)
	// The seeder believes it has the file; what it now serves is wrong.
	if err := os.WriteFile(seeded, make([]byte, 1<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var told []string
	_, err := TorrentFile(ctx, tf, Options{Quarantine: t.TempDir(), NoUpload: true, Offline: true,
		Peers: []string{peer}, Poll: 50 * time.Millisecond, Report: func(s string) { told = append(told, s) }})
	if err == nil {
		t.Fatal("a download of altered data succeeded")
	}
	if !slices.ContainsFunc(told, func(s string) bool { return strings.HasPrefix(s, "banned peer 127.0.0.1") }) {
		t.Fatalf("reported %q", told)
	}
}
