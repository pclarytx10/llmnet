package modelid

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestHashDirAndID(t *testing.T) {
	root := t.TempDir()
	write(t, root, "b.safetensors", "weights")
	write(t, root, "a/config.json", "{}")
	write(t, root, ".git/HEAD", "ignored")
	write(t, root, "model.sig", "ignored")

	files, err := HashDir(root, DefaultIgnore)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].Path != "a/config.json" || files[1].Path != "b.safetensors" {
		t.Fatalf("unexpected files: %+v", files)
	}
	id1, err := ID(files)
	if err != nil {
		t.Fatal(err)
	}
	// Order must not matter.
	id2, _ := ID([]File{files[1], files[0]})
	if id1 != id2 {
		t.Fatal("ID depends on input order")
	}
	// Content must matter.
	write(t, root, "b.safetensors", "weightz")
	files2, _ := HashDir(root, DefaultIgnore)
	if id3, _ := ID(files2); id3 == id1 {
		t.Fatal("ID did not change with content")
	}
}

func TestRejectsBadPaths(t *testing.T) {
	d := "0000000000000000000000000000000000000000000000000000000000000000"
	for _, p := range []string{"../x", "/abs", "a//b", "a/./b", "a\\b", ""} {
		if _, err := ID([]File{{Path: p, SHA256: d}}); err == nil {
			t.Errorf("accepted %q", p)
		}
	}
	if _, err := ID([]File{{Path: "a", SHA256: d}, {Path: "a", SHA256: d}}); err == nil {
		t.Error("accepted duplicate path")
	}
}

func TestRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	write(t, root, "real", "x")
	if err := os.Symlink("/etc/passwd", filepath.Join(root, "link")); err != nil {
		t.Skip(err)
	}
	if _, err := HashDir(root, nil); err == nil {
		t.Fatal("accepted symlink")
	}
}
