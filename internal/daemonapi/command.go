package daemonapi

import (
	"os"
	"os/exec"
	"strings"

	"github.com/pclarytx10/llmnet/internal/store"
)

// Command is what a person types to run this binary: "llmnet" when that is
// what's on PATH, otherwise the full path.
func Command() string {
	exe, err := os.Executable()
	if err != nil {
		return "llmnet"
	}
	if found, err := exec.LookPath("llmnet"); err == nil {
		a, aerr := os.Stat(found)
		b, berr := os.Stat(exe)
		if aerr == nil && berr == nil && os.SameFile(a, b) {
			return "llmnet"
		}
	}
	if strings.ContainsAny(exe, " \t'\"$`\\") {
		return "'" + strings.ReplaceAll(exe, "'", `'\''`) + "'"
	}
	return exe
}

// ApproveCommand is what a person runs to approve job id. In higher-security
// mode it is the root-owned binary under sudo, with -k so that a cached
// password from earlier doesn't answer for them.
func ApproveCommand(id string) string {
	if store.SystemInstalled() {
		return "sudo -k " + SystemBinary + " approve " + id
	}
	return Command() + " approve " + id
}
