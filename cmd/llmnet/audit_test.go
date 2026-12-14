package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommandsAreLogged(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root's commands are not logged here")
	}
	root := t.TempDir()
	t.Setenv("LLMNET_STORE", root)
	logCommand("verify")
	logCommand("daemon")
	logCommand("no-such-command /secret/path")
	b, err := os.ReadFile(filepath.Join(root, "cli-calls.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	log := string(b)
	if strings.Count(log, "\n") != 1 || !strings.Contains(log, `"command":"verify"`) ||
		!strings.Contains(log, `"parent":"`) || strings.Contains(log, "secret") {
		t.Fatal(log)
	}
}
