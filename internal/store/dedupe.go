package store

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"

	"github.com/pclarytx10/llmnet/internal/modelid"
)

// minShared is the smallest file worth sharing between models.
const minShared = 1 << 20

// share replaces files in stage that an installed model already holds with
// hard links to them, so that each is kept once. It is only a saving: where a
// link can't be made, the staged copy stays. Installed files are read-only,
// and removing a model removes its names, not a file another model names.
func (s *Store) share(stage string, files []modelid.File) {
	installed, err := s.List()
	if err != nil {
		return
	}
	type content struct {
		sha  string
		size int64
	}
	have := map[content]string{}
	for _, r := range installed {
		for _, f := range r.Files {
			have[content{f.SHA256, f.Size}] = filepath.Join(s.modelDir(r.ModelID), filepath.FromSlash(f.Path))
		}
	}
	for _, f := range files {
		old, ok := have[content{f.SHA256, f.Size}]
		if !ok || f.Size < minShared || hashFile(old) != f.SHA256 {
			continue // not held, or what is held has been changed
		}
		dst := filepath.Join(stage, filepath.FromSlash(f.Path))
		link := dst + ".link"
		if os.Link(old, link) != nil {
			continue
		}
		if os.Rename(link, dst) != nil {
			os.Remove(link)
		}
	}
}

func hashFile(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}
