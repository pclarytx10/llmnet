package service

import (
	"os/exec"
	"strings"
	"testing"
)

func TestFiles(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		path, content, enable, err := User(goos, "/opt/my tools/llmnet")
		if err != nil || path == "" || enable == "" || !strings.Contains(content, "/opt/my tools/llmnet") {
			t.Fatal(goos, content, err)
		}
		script, err := System(goos, "/home/me/my tools/llmnet", strings.Repeat("a", 64))
		if err != nil {
			t.Fatal(err)
		}
		c := exec.Command("sh", "-n")
		c.Stdin = strings.NewReader(script)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", goos, err, out)
		}
	}
	for _, bad := range []string{"relative/llmnet", "/tmp/a'; rm -rf /; '", "/tmp/$(id)"} {
		if _, err := System("linux", bad, strings.Repeat("a", 64)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
