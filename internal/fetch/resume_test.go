package fetch

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"golang.org/x/time/rate"

	"github.com/pclarytx10/llmnet/internal/modelid"
)

// TestResume stops a download part way and fetches again into the same
// quarantine: what had arrived must not be downloaded twice.
func TestResume(t *testing.T) {
	src := t.TempDir()
	model := filepath.Join(src, "tiny-model")
	os.MkdirAll(model, 0o755)
	big := make([]byte, 4<<20)
	rand.Read(big)
	os.WriteFile(filepath.Join(model, "model.safetensors"), big, 0o644)
	os.WriteFile(filepath.Join(model, "config.json"), []byte(`{}`), 0o644)

	info := metainfo.Info{PieceLength: 256 << 10}
	if err := info.BuildFromFilePath(model); err != nil {
		t.Fatal(err)
	}
	infoBytes, _ := bencode.Marshal(info)
	mi := &metainfo.MetaInfo{InfoBytes: infoBytes}
	tf := filepath.Join(t.TempDir(), "m.torrent")
	f, _ := os.Create(tf)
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
	cfg.UploadRateLimiter = rate.NewLimiter(2<<20, 256<<10) // about 2 s in all
	seeder, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer seeder.Close()
	st, _ := seeder.AddTorrent(mi)
	<-st.GotInfo()
	st.VerifyData()

	q := t.TempDir()
	o := Options{
		Quarantine: q, NoUpload: true, Offline: true,
		Peers: []string{fmt.Sprintf("127.0.0.1:%d", seeder.LocalPort())},
		Poll:  20 * time.Millisecond,
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	first, stop := context.WithCancel(ctx)
	var had int64
	o.Progress = func(done, total int64) {
		if done >= total/2 && done < total {
			had = done
			stop()
		}
	}
	if _, err := TorrentFile(first, tf, o); err == nil {
		t.Fatal("the first download wasn't interrupted")
	}

	o.Progress = nil
	res, err := TorrentFile(ctx, tf, o)
	if err != nil {
		t.Fatal(err)
	}
	var again int64
	for _, s := range res.Sources {
		again += s.Bytes
	}
	t.Logf("had %d of %d, downloaded %d more", had, res.Size, again)
	// Pieces that were only part way are fetched again, so ask only that a
	// good share of the file wasn't.
	if again > res.Size-res.Size/8 {
		t.Fatalf("downloaded %d bytes again after having %d of %d", again, had, res.Size)
	}
	want, _ := modelid.HashDir(model, nil)
	got, err := modelid.HashDir(res.Dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantID, _ := modelid.ID(want)
	gotID, _ := modelid.ID(got)
	if wantID != gotID {
		t.Fatalf("resumed download differs: %+v vs %+v", got, want)
	}
}
