package daemonapi

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/pclarytx10/llmnet/internal/store"
)

// SystemBinary is where the setup script puts the root-owned binary that
// higher-security mode runs and approves with.
const SystemBinary = "/usr/local/libexec/llmnet/llmnet"

// SystemSocket is the higher-security daemon's socket.
func SystemSocket() string {
	if runtime.GOOS == "darwin" {
		return store.SystemRoot + "/run/daemon.sock"
	}
	return "/run/llmnet/daemon.sock"
}

// DefaultSocket is where clients look for the daemon: $LLMNET_SOCKET, else
// the system socket in higher-security mode, else the standard-mode one. Root
// ignores the variable there, so that `sudo llmnet approve` can't be pointed
// elsewhere.
func DefaultSocket() (string, error) {
	system := store.SystemInstalled()
	if system && os.Geteuid() == 0 {
		return SystemSocket(), nil
	}
	if s := os.Getenv("LLMNET_SOCKET"); s != "" {
		return s, nil
	}
	if system {
		return SystemSocket(), nil
	}
	return userSocket()
}

// userSocket is in a directory private to the user: Application Support on
// macOS, or $XDG_RUNTIME_DIR/llmnet on Linux.
func userSocket() (string, error) {
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" && runtime.GOOS != "darwin" {
		return filepath.Join(d, "llmnet", "daemon.sock"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "llmnet", "daemon.sock"), nil
	}
	root, err := store.UserRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "run", "daemon.sock"), nil
}
