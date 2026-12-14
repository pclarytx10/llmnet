package fetch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"github.com/pclarytx10/llmnet/internal/modelid"
)

// TestMagnetFromLocalSeeder runs a real swarm of two clients on localhost:
// a seeder with a small "model" and the fetch back end, which gets only the
// magnet link and the seeder's address. The downloaded files must hash to
// the same model ID as the originals.
func TestMagnetFromLocalSeeder(t *testing.T) {
	src := t.TempDir()
	model := filepath.Join(src, "tiny-model")
	os.MkdirAll(model, 0o755)
	os.WriteFile(filepath.Join(model, "model.safetensors"), make([]byte, 3<<20), 0o644)
	os.WriteFile(filepath.Join(model, "config.json"), []byte(`{"arch":"test"}`), 0o644)

	info := metainfo.Info{PieceLength: 256 << 10}
	if err := info.BuildFromFilePath(model); err != nil {
		t.Fatal(err)
	}
	infoBytes, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	mi := &metainfo.MetaInfo{InfoBytes: infoBytes}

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
	defer seeder.Close()
	st, err := seeder.AddTorrent(mi)
	if err != nil {
		t.Fatal(err)
	}
	<-st.GotInfo()
	if err := st.VerifyData(); err != nil {
		t.Fatal(err)
	}

	h := mi.HashInfoBytes()
	magnet := mi.Magnet(&h, &info).String()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	q := t.TempDir()
	res, err := Magnet(ctx, magnet, Options{
		Quarantine: q,
		NoUpload:   true,
		Offline:    true,
		Peers:      []string{fmt.Sprintf("127.0.0.1:%d", seeder.LocalPort())},
		Poll:       50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}

	// No partial files may be left behind.
	filepath.WalkDir(res.Dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(p, ".part") {
			t.Errorf("partial file left in quarantine: %s", p)
		}
		return nil
	})

	want, _ := modelid.HashDir(model, nil)
	got, err := modelid.HashDir(res.Dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantID, _ := modelid.ID(want)
	gotID, _ := modelid.ID(got)
	if wantID != gotID {
		t.Fatalf("model ID mismatch after download: %s != %s\nwant %+v\ngot  %+v", gotID, wantID, want, got)
	}

	// The one seeder served everything.
	if len(res.Sources) != 1 || res.Sources[0].Kind != "peer" || res.Sources[0].Bytes != res.Size ||
		!strings.HasPrefix(res.Sources[0].Address, "127.0.0.1:") {
		t.Errorf("sources = %+v, want the local seeder with %d bytes", res.Sources, res.Size)
	}
}

// TestTorrentFileFromLocalSeeder fetches the same way from a .torrent file,
// which carries the file list, so no metadata exchange is needed.
func TestTorrentFileFromLocalSeeder(t *testing.T) {
	src := t.TempDir()
	model := filepath.Join(src, "tiny-model")
	os.MkdirAll(model, 0o755)
	os.WriteFile(filepath.Join(model, "model.safetensors"), make([]byte, 1<<20), 0o644)

	info := metainfo.Info{PieceLength: 256 << 10}
	if err := info.BuildFromFilePath(model); err != nil {
		t.Fatal(err)
	}
	infoBytes, _ := bencode.Marshal(info)
	mi := &metainfo.MetaInfo{InfoBytes: infoBytes, UrlList: []string{"https://webseed.example/x/"}}
	tf := filepath.Join(t.TempDir(), "m.torrent")
	f, _ := os.Create(tf)
	if err := mi.Write(f); err != nil {
		t.Fatal(err)
	}
	f.Close()

	if hosts, err := WebSeedHosts(tf); err != nil || len(hosts) != 1 || hosts[0] != "webseed.example" {
		t.Fatalf("web seed hosts %v %v", hosts, err)
	}

	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = src
	cfg.Seed = true
	cfg.NoDHT = true
	cfg.DisableTrackers = true
	cfg.DisableWebseeds = true
	cfg.ListenPort = 0
	seeder, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer seeder.Close()
	st, _ := seeder.AddTorrent(mi)
	<-st.GotInfo()
	st.VerifyData()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res, err := TorrentFile(ctx, tf, Options{
		Quarantine: t.TempDir(),
		NoUpload:   true,
		Offline:    true,
		Peers:      []string{fmt.Sprintf("127.0.0.1:%d", seeder.LocalPort())},
		Poll:       50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	want, _ := modelid.HashDir(model, nil)
	got, _ := modelid.HashDir(res.Dir, nil)
	wantID, _ := modelid.ID(want)
	gotID, _ := modelid.ID(got)
	if wantID != gotID {
		t.Fatalf("mismatch: %+v vs %+v", got, want)
	}
}

func TestMagnetWithNoPeersGivesUp(t *testing.T) {
	_, err := Magnet(context.Background(), "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567",
		Options{Quarantine: t.TempDir(), Offline: true, MetadataTimeout: 100 * time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "file list") {
		t.Fatalf("err = %v", err)
	}
}
