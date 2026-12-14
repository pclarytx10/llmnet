package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pclarytx10/llmnet/internal/trust"
)

// TestRealManifest checks that the daemon's stricter rules still accept a
// manifest signed by OpenFace's witnesses.
func TestRealManifest(t *testing.T) {
	paths, _ := filepath.Glob("../../testdata/openface/qwen2.5-0.5b-instruct-4bit.json")
	if len(paths) == 0 {
		t.Skip("no OpenFace fixtures")
	}
	// The built-in trust list, with no policy of the user's on top.
	dir := t.TempDir()
	m := &Manager{opts: Options{Rules: func() (*trust.Rules, error) { return trust.Load(dir) }}}
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		v, err := m.verify(raw, nil)
		if err != nil {
			t.Errorf("%s: %v", filepath.Base(p), err)
			continue
		}
		t.Logf("%s: %s, %d bytes, limit %d", filepath.Base(p), v.attested.RepoID, v.size, v.source.MaxBytes)
	}
}
