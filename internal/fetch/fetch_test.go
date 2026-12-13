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
}
