package daemonapi

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/pclarytx10/llmnet/internal/store"
)

// DefaultSocket is the standard-mode socket, in a directory private to the
// user: $LLMNET_SOCKET, or Application Support on macOS, or
// $XDG_RUNTIME_DIR/llmnet on Linux.
func DefaultSocket() (string, error) {
	if s := os.Getenv("LLMNET_SOCKET"); s != "" {
		return s, nil
	}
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
	root, err := store.DefaultRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "run", "daemon.sock"), nil
}
