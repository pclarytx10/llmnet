package catalog

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pclarytx10/llmnet/internal/openface"
)

// FuzzSnapshot feeds search a hostile catalog: whatever it returns must hold
// only plain strings.
func FuzzSnapshot(f *testing.F) {
	if raw, err := os.ReadFile("../../testdata/openface/qwen2.5-0.5b-instruct-4bit.json"); err == nil {
		f.Add(raw)
	}
	f.Add([]byte(`{"manifest":{"repo_type":"model","repo_id":"a/b","license":"x\u001b","files":[{"path":"w.gguf"}]}}`))
	p := filepath.Join(f.TempDir(), "snapshot.jsonl")
	c := &Client{Witnesses: openface.DefaultWitnesses}
	f.Fuzz(func(t *testing.T, b []byte) {
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Skip()
		}
		got, _, err := c.Search(p, Query{All: true})
		if err != nil {
			return
		}
		for _, r := range got {
			for _, s := range append([]string{r.Name, r.Revision, r.License, r.ModelID}, r.Formats...) {
				if !plain(s) {
					t.Fatalf("unfenced %q", s)
				}
			}
		}
	})
}
