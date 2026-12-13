package store

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/pclarytx10/llmnet/internal/modelid"
)

// safetensors builds a minimal valid safetensors file.
func safetensors(data []byte) []byte {
	hdr := []byte(`{"w":{"dtype":"U8","shape":[` + itoa(len(data)) + `],"data_offsets":[0,` + itoa(len(data)) + `]}}`)
	out := make([]byte, 8)
	binary.LittleEndian.PutUint64(out, uint64(len(hdr)))
	out = append(out, hdr...)
	return append(out, data...)
}

func itoa(n int) string { return strconv.Itoa(n) }

func writeFile(t *testing.T, root, rel string, body []byte) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, body, 0o644); err != nil {
		t.Fatal(err)
	}
}

// quarantine creates a model in a quarantine dir and returns a receipt
// built from its hashes, as a verified signature would provide.
func quarantine(t *testing.T, files map[string][]byte) (string, Receipt) {
	t.Helper()
	q := t.TempDir()
	for p, b := range files {
		writeFile(t, q, p, b)
	}
	list, err := modelid.HashDir(q, nil)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := modelid.ID(list)
	return q, Receipt{ModelID: id, Tier: "mirror_attested", Source: "openface", Signer: "test-witness", Files: list}
}

func goodModel() map[string][]byte {
	return map[string][]byte{
		"model.safetensors":  safetensors([]byte("0123456789")),
		"config.json":        []byte(`{"arch":"test"}`),
		"sub/tokenizer.json": []byte(`{}`),
	}
}

func TestInstallListPathVerify(t *testing.T) {
	s := openStore(t)
	q, r := quarantine(t, goodModel())
	dir, err := s.Install(q, r)
	if err != nil {
		t.Fatal(err)
	}
	// Files are read-only and the quarantine copies are gone.
	st, _ := os.Stat(filepath.Join(dir, "model.safetensors"))
	if st.Mode().Perm()&0o222 != 0 {
		t.Errorf("installed file is writable: %v", st.Mode())
	}
	if _, err := os.Stat(filepath.Join(q, "model.safetensors")); !os.IsNotExist(err) {
		t.Error("file still in quarantine")
	}
	if err := os.WriteFile(filepath.Join(dir, "new"), []byte("x"), 0o644); err == nil {
		t.Error("model directory is writable")
	}
	list, _ := s.List()
	if len(list) != 1 || list[0].ModelID != r.ModelID || list[0].SizeBytes == 0 {
		t.Fatalf("list %+v", list)
	}
	p, rec, err := s.Path(r.ModelID)
	if err != nil || p != dir || rec.Signer != "test-witness" {
		t.Fatalf("path %q %+v %v", p, rec, err)
	}
	if err := s.Verify(r.ModelID); err != nil {
		t.Fatal(err)
	}
	// Installing again reports the existing copy.
	q2, r2 := quarantine(t, goodModel())
	if _, err := s.Install(q2, r2); !errors.Is(err, ErrAlreadyInstalled) {
		t.Fatalf("second install: %v", err)
	}
}

// A file swapped in quarantine after it was verified must be caught.
func TestSwapAfterVerification(t *testing.T) {
	s := openStore(t)
	q, r := quarantine(t, goodModel())
	writeFile(t, q, "config.json", []byte(`{"arch":"evil"}`))
	if _, err := s.Install(q, r); err == nil || !strings.Contains(err.Error(), "digest mismatch") {
		t.Fatalf("swap not caught: %v", err)
	}
	if list, _ := s.List(); len(list) != 0 {
		t.Fatal("something was installed")
	}
	entries, _ := os.ReadDir(filepath.Join(s.Root, "staging"))
	if len(entries) != 0 {
		t.Error("staging not cleaned up")
	}
}

func TestSymlinkInQuarantine(t *testing.T) {
	s := openStore(t)
	q, r := quarantine(t, goodModel())
	os.Remove(filepath.Join(q, "config.json"))
	os.Symlink("/etc/passwd", filepath.Join(q, "config.json"))
	if _, err := s.Install(q, r); err == nil {
		t.Fatal("symlink installed")
	}
}

func TestRefusedFormats(t *testing.T) {
	s := openStore(t)
	for _, bad := range []string{"pytorch_model.bin", "model.pt", "modeling_x.py", "lib.so", "weights.unknown"} {
		files := goodModel()
		files[bad] = []byte("x")
		q, r := quarantine(t, files)
		if _, err := s.Install(q, r); err == nil || !strings.Contains(err.Error(), "refusing to install") {
			t.Errorf("%s: %v", bad, err)
		}
	}
	// Known plain names are fine.
	files := goodModel()
	files["LICENSE"] = []byte("Apache-2.0")
	q, r := quarantine(t, files)
	if _, err := s.Install(q, r); err != nil {
		t.Errorf("LICENSE refused: %v", err)
	}
}

func TestBadHeaders(t *testing.T) {
	cases := map[string][]byte{
		"model.safetensors": []byte("not a safetensors file at all"),
		"model.gguf":        []byte("GGML-old-format-file"),
	}
	for name, body := range cases {
		s := openStore(t)
		q, r := quarantine(t, map[string][]byte{name: body, "config.json": []byte("{}")})
		if _, err := s.Install(q, r); err == nil {
			t.Errorf("%s with a bad header installed", name)
		}
	}
	// Offsets past the end of the file.
	hdr := []byte(`{"w":{"dtype":"F32","shape":[1000],"data_offsets":[0,4000]}}`)
	b := make([]byte, 8)
	binary.LittleEndian.PutUint64(b, uint64(len(hdr)))
	b = append(append(b, hdr...), 1, 2, 3)
	s := openStore(t)
	q, r := quarantine(t, map[string][]byte{"model.safetensors": b})
	if _, err := s.Install(q, r); err == nil {
		t.Error("safetensors with out-of-range offsets installed")
	}
}

func TestReceiptMustMatchFiles(t *testing.T) {
	s := openStore(t)
	q, r := quarantine(t, goodModel())
	r.ModelID = strings.Repeat("0", 64)
	if _, err := s.Install(q, r); err == nil {
		t.Fatal("mismatched model ID accepted")
	}
}

func TestGGUFAccepted(t *testing.T) {
	g := []byte("GGUF")
	g = binary.LittleEndian.AppendUint32(g, 3)
	g = binary.LittleEndian.AppendUint64(g, 1)
	g = binary.LittleEndian.AppendUint64(g, 2)
	s := openStore(t)
	q, r := quarantine(t, map[string][]byte{"model.gguf": g})
	if _, err := s.Install(q, r); err != nil {
		t.Fatal(err)
	}
}

func openStore(t *testing.T) *Store {
	t.Helper()
	root := t.TempDir()
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	// Installed models are read-only; let the test cleanup delete them.
	t.Cleanup(func() { makeWritable(root) })
	return s
}

func TestTierUpgradeWithoutDownload(t *testing.T) {
	s := openStore(t)
	q, r := quarantine(t, goodModel())
	if _, err := s.Install(q, r); err != nil {
		t.Fatal(err)
	}
	pub := r
	pub.Tier, pub.Source, pub.Signer = "publisher_signed", "oms", "key sha256:abcd"
	got, err := s.AddSignature(pub)
	if err != nil {
		t.Fatal(err)
	}
	if got.Tier != "publisher_signed" || len(got.Signatures) != 2 {
		t.Fatalf("receipt %+v", got)
	}
	// A weaker signature is recorded but doesn't lower the tier.
	w := r
	w.Signer = "another-witness"
	got, err = s.AddSignature(w)
	if !errors.Is(err, ErrNotUpgraded) || got.Tier != "publisher_signed" || len(got.Signatures) != 3 {
		t.Fatalf("weaker signature: %v %+v", err, got)
	}
	// A signature over different files is refused.
	bad := pub
	bad.Files = append([]modelid.File(nil), r.Files...)
	bad.Files[0].SHA256 = strings.Repeat("e", 64)
	if _, err := s.AddSignature(bad); err == nil {
		t.Fatal("signature over other files accepted")
	}
}
