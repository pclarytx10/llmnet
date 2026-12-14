package daemonapi

import (
	"os"
	"os/exec"
	"strings"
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
