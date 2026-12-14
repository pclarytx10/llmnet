package daemonapi

import (
	"os"
	"os/exec"
	"strings"

	"github.com/pclarytx10/llmnet/internal/authz"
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
// mode it is the root-owned binary: by itself where it can show the macOS
// dialog, otherwise as SudoApproveCommand.
func ApproveCommand(id string) string {
	if !store.SystemInstalled() {
		return Command() + " approve " + id
	}
	if authz.Supported {
		return SystemBinary + " approve " + id
	}
	return SudoApproveCommand(id)
}

// SudoApproveCommand approves job id as root in higher-security mode, with -k
// so that a cached password from earlier doesn't answer for the person.
func SudoApproveCommand(id string) string {
	return "sudo -k " + SystemBinary + " approve " + id
}
