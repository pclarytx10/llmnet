package store

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/pclarytx10/llmnet/internal/modelid"
)

func TestIdenticalFilesAreKeptOnce(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { makeWritable(s.Root) })
	h := []byte(`{"w":{"dtype":"U8","shape":[2097152],"data_offsets":[0,2097152]}}`)
	weights := append(append(binary.LittleEndian.AppendUint64(nil, uint64(len(h))), h...), make([]byte, 2<<20)...)
	install := func(note string) string {
		t.Helper()
		src := t.TempDir()
		for name, b := range map[string][]byte{"model.safetensors": weights, "README.md": []byte(note)} {
			if err := os.WriteFile(filepath.Join(src, name), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(src, "note.txt"), []byte(note), 0o600); err != nil {
			t.Fatal(err)
		}
		files, err := modelid.HashDir(src, nil)
		if err != nil {
			t.Fatal(err)
		}
		id, err := modelid.ID(files)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Install(src, Receipt{ModelID: id, Tier: "mirror_attested", Files: files}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	stat := func(id string) os.FileInfo {
		t.Helper()
		st, err := os.Stat(filepath.Join(s.modelDir(id), "model.safetensors"))
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	a, b := install("one"), install("two")
	if !os.SameFile(stat(a), stat(b)) {
		t.Fatal("the same weights were stored twice")
	}
	if err := s.Remove(a); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(b); err != nil {
		t.Fatal("removing one model damaged the other:", err)
	}

	// A copy that has been changed is not shared.
	p := filepath.Join(s.modelDir(b), "model.safetensors")
	if err := os.Chmod(p, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := install("three")
	if os.SameFile(stat(b), stat(c)) {
		t.Fatal("linked to a changed file")
	}
	if err := s.Verify(c); err != nil {
		t.Fatal(err)
	}
}
