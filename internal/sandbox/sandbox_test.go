package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == Arg {
		os.Exit(Child(os.Args[2]))
	}
	os.Exit(m.Run())
}

func TestSandboxedCheck(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if err := Check(write("good.json", `{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := Check(write("bad.json", `{`)); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatal(err)
	}
	if err := Check(write("bad.safetensors", "nonsense here")); err == nil || !strings.Contains(err.Error(), "safetensors") {
		t.Fatal(err)
	}
	if err := Check(write("notes.txt", "anything")); err != nil {
		t.Fatal(err)
	}
}

// The child must not be able to read or make files, or use the network.
func TestConfinement(t *testing.T) {
	in, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	got, err := run(probe, in)
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatal("the child could:", got)
	}
}

// The control for the test above: unconfined, the probe does notice.
func TestProbeNotices(t *testing.T) {
	if err := escapes(); err == nil {
		t.Fatal("the probe reports nothing even unconfined")
	}
}
