package inspect

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/pclarytx10/llmnet/internal/catalog"
	"github.com/pclarytx10/llmnet/internal/openface"
	"github.com/pclarytx10/llmnet/internal/store"
	"github.com/pclarytx10/llmnet/internal/trust"
)

const name = "mlx-community/Qwen2.5-0.5B-Instruct-4bit"

func TestModel(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/openface/qwen2.5-0.5b-instruct-4bit.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := openface.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	line, _ := json.Marshal(map[string]any{"manifest": m, "seeder_count": 3})
	snapshot := filepath.Join(t.TempDir(), "snapshot.jsonl")
	if err := os.WriteFile(snapshot, append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := &catalog.Client{Witnesses: openface.DefaultWitnesses}

	r, err := Model(c, snapshot, name, s)
	if err != nil {
		t.Fatal(err)
	}
	if r.Tier != "mirror_attested" || r.SizeBytes != 289599545 || len(r.Files) != 10 || !r.Installable || r.Installed ||
		r.CatalogSeeders != 3 || !slices.Contains(r.WebSeedHosts, "huggingface.co") || r.DoesNotProve == "" || r.Protection.Name == "" {
		t.Fatalf("%+v", r)
	}

	c.Allowed = func(string, string, string, int64) error { return trust.ErrRefused }
	if r, err = Model(c, snapshot, name, s); err != nil || r.Installable || r.Refused == "" {
		t.Fatal("policy ignored:", r, err)
	}
	if _, err := Model(c, snapshot, "no/such", s); err == nil {
		t.Fatal("found a model that isn't there")
	}
}

func TestCheck(t *testing.T) {
	r := &Report{SizeBytes: 11 << 30, Files: []File{{"model.safetensors", 10 << 30}, {"config.json", 1 << 30}}}
	got := Check(r, Machine{FreeDiskBytes: 20 << 30, MemoryBytes: 8 << 30, GPUBytes: []int64{8 << 30, 8 << 30}})
	if got.Disk != "fits" || got.Memory != "too_large" || got.GPU != "fits" || got.MemoryNeeded != 12<<30 {
		t.Fatalf("%+v", got)
	}
	got = Check(r, Machine{FreeDiskBytes: 1 << 30, UnifiedMemory: true})
	if got.Disk != "too_large" || got.Memory != "unknown" || got.GPU != "unified" {
		t.Fatalf("%+v", got)
	}
	if got = Check(r, Machine{}); got.GPU != "none_found" {
		t.Fatalf("%+v", got)
	}
	if !slices.Equal(parseMiB("24576\n24576\n[N/A]\n"), []int64{24576 << 20, 24576 << 20}) {
		t.Fatal(parseMiB("24576\n24576\n"))
	}
}

func TestThisMachine(t *testing.T) {
	m := ThisMachine(context.Background(), filepath.Join(t.TempDir(), "not", "there", "yet"))
	if m.FreeDiskBytes <= 0 || m.MemoryBytes <= 0 {
		t.Fatalf("%+v", m)
	}
}
