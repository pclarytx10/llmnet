package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"github.com/pclarytx10/llmnet/internal/fetch"
	"github.com/pclarytx10/llmnet/internal/openface"
)

// Source is where an approved job downloads from. Everything in it comes from
// the signed manifest, except the torrent's file layout, which must hash to
// the signed infohash.
type Source struct {
	Torrent  []byte            // .torrent, or empty
	Magnet   string            // used when Torrent is empty
	MaxBytes int64             // refuse a torrent larger than this
	MaxRate  int64             // bytes a second; 0 is no limit
	Report   func(what string) // told of peers or web seeds that sent bad data
}

// Fetcher downloads s into the quarantine directory and returns the directory
// holding the model's files.
type Fetcher func(ctx context.Context, s Source, quarantine string, progress func(done, total int64)) (string, error)

// metadataTimeout stops a magnet link nobody answers from holding the one
// download slot for good.
const metadataTimeout = 3 * time.Minute

// Torrent is the built-in Fetcher.
func Torrent(ctx context.Context, s Source, quarantine string, progress func(done, total int64)) (string, error) {
	o := fetch.Options{Quarantine: quarantine, NoUpload: true, Progress: progress, MaxBytes: s.MaxBytes, MetadataTimeout: metadataTimeout,
		MaxRate: s.MaxRate, Report: s.Report}
	var res *fetch.Result
	var err error
	if len(s.Torrent) == 0 {
		res, err = fetch.Magnet(ctx, s.Magnet, o)
	} else {
		if err := os.MkdirAll(quarantine, 0o700); err != nil {
			return "", err
		}
		p := filepath.Join(quarantine, ".source.torrent")
		if err := os.WriteFile(p, s.Torrent, 0o600); err != nil {
			return "", err
		}
		res, err = fetch.TorrentFile(ctx, p, o)
	}
	if err != nil {
		return "", err
	}
	st, err := os.Stat(res.Dir)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return filepath.Dir(res.Dir), nil // single-file torrent
	}
	return res.Dir, nil
}

// source builds the download source for a verified manifest.
func source(m *openface.Manifest, torrentFile []byte) (Source, error) {
	// The most the signed file list can need, allowing for the padding a
	// hybrid torrent adds after each file.
	const maxPiece = 64 << 20
	if m.PieceLength < 0 || m.PieceLength > maxPiece {
		return Source{}, errors.New("manifest piece length is out of range")
	}
	s := Source{MaxBytes: 1 << 20}
	for _, f := range m.Files {
		if f.SizeBytes < 0 || f.SizeBytes > 1<<50 {
			return Source{}, errors.New("manifest file size is out of range")
		}
		s.MaxBytes += f.SizeBytes + m.PieceLength
		if s.MaxBytes > 1<<52 {
			return Source{}, errors.New("manifest total size is out of range")
		}
	}
	if len(torrentFile) == 0 {
		if !strings.HasPrefix(m.MagnetURI, "magnet:?") {
			return Source{}, errors.New("manifest has no magnet link; supply its .torrent file")
		}
		s.Magnet = m.MagnetURI
		return s, nil
	}
	mi, err := metainfo.Load(bytes.NewReader(torrentFile))
	if err != nil {
		return Source{}, fmt.Errorf("read torrent: %w", err)
	}
	v2 := sha256.Sum256(mi.InfoBytes)
	got, want := hex.EncodeToString(v2[:]), m.InfoHashV2
	if want == "" {
		got, want = mi.HashInfoBytes().HexString(), m.InfoHashV1
	}
	if !strings.EqualFold(got, want) {
		return Source{}, errors.New("torrent does not match the infohash in the signed manifest")
	}
	// The infohash doesn't cover web seeds or trackers; use the signed ones.
	clean := metainfo.MetaInfo{InfoBytes: mi.InfoBytes, PieceLayers: mi.PieceLayers, UrlList: m.WebSeeds}
	for _, tr := range m.Trackers {
		clean.AnnounceList = append(clean.AnnounceList, []string{tr})
	}
	b, err := bencode.Marshal(clean)
	if err != nil {
		return Source{}, err
	}
	s.Torrent = b
	return s, nil
}
