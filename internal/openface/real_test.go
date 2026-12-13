package openface

import (
	"os"
	"testing"

	"github.com/pclarytx10/llmnet/internal/modelid"
)

func loadFixture(t *testing.T) *Manifest {
	t.Helper()
	b, err := os.ReadFile("../../testdata/openface/qwen2.5-0.5b-instruct-4bit.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestRealManifest checks a manifest fetched from openface.co on
// 2026-12-13 against OpenFace's pinned witness keys.
func TestRealManifest(t *testing.T) {
	m := loadFixture(t)
	a, err := Verify(m, DefaultWitnesses, modelid.DefaultIgnore)
	if err != nil {
		t.Fatal(err)
	}
	if a.Tier != "mirror_attested" || a.RepoID != "mlx-community/Qwen2.5-0.5B-Instruct-4bit" || a.Pickle {
		t.Fatalf("unexpected result %+v", a)
	}
	// The manifest's own witness_id is "openface-idx-10g-queue"; with a v1
	// signature that name is unsigned, so the pinned name must win.
	if a.Witness != "openface-epyc-datasets" || a.SignatureType != "v1" {
		t.Errorf("witness %q type %q", a.Witness, a.SignatureType)
	}
	for _, f := range a.Files {
		if f.Path == ".gitattributes" {
			t.Error(".gitattributes should be left out of the model ID")
		}
	}
	if len(a.Files) != 10 {
		t.Errorf("want 10 files, got %d", len(a.Files))
	}
	t.Logf("model ID %s", a.ModelID)
}
