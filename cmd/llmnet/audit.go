package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/pclarytx10/llmnet/internal/daemonapi"
	"github.com/pclarytx10/llmnet/internal/store"
)

// logged are the commands written to the CLI's log (design rule 7). The
// daemon and the MCP server keep their own.
var logged = []string{"modelid", "verify", "verify-openface", "install", "attest", "trust",
	"setup", "migrate", "search", "request", "approve", "deny", "remove", "cancel",
	"jobs", "status", "list", "path", "fetch", "netcheck"}

// logCommand records that a command was run, and by what. Arguments are left
// out: they can hold paths. It is written before the command runs, since some
// commands exit from inside, and a log that can't be written stops nothing.
func logCommand(name string) {
	// As root, the file under the user's home would become root's, and the
	// user could no longer write to it.
	if os.Geteuid() == 0 || !slices.Contains(logged, name) {
		return
	}
	root, err := store.UserRoot()
	if err != nil {
		return
	}
	line, err := json.Marshal(struct {
		Time    time.Time `json:"time"`
		Command string    `json:"command"`
		UID     int       `json:"uid"`
		Parent  string    `json:"parent,omitempty"` // the process that ran it
		PID     int       `json:"parent_pid"`
	}{time.Now().UTC(), name, os.Getuid(), daemonapi.ProcessName(os.Getppid()), os.Getppid()})
	if err != nil || os.MkdirAll(root, 0o700) != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(root, "cli-calls.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	f.Write(append(line, '\n'))
}
