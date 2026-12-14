package openface

import (
	"os"
	"testing"

	"github.com/pclarytx10/llmnet/internal/modelid"
)

func FuzzManifest(f *testing.F) {
	if raw, err := os.ReadFile("../../testdata/openface/qwen2.5-0.5b-instruct-4bit.json"); err == nil {
		f.Add(raw)
	}
	f.Add([]byte(`{"manifest":{}}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		if m, err := Parse(b); err == nil {
			Verify(m, DefaultWitnesses, modelid.DefaultIgnore)
		}
	})
}
