package mcpserver

import (
	"errors"
	"path/filepath"

	"github.com/pclarytx10/llmnet/internal/store"
)

// AllowDirs are folders, besides the model store, that tools may read. The CLI
// sets it from `llmnet mcp --allow-dir`; no tool can change it.
var AllowDirs []string

// One message for a path that is missing and one that is out of bounds, so a
// refusal doesn't say what exists.
var errNotAllowed = errors.New("llmnet can't read that path: it is missing, or outside the model store and the folders the user allowed. The user can allow a folder with `llmnet mcp --allow-dir`")

// readable returns path with its symlinks resolved, if it is inside the model
// store or an allowed folder. An agent limited to MCP must not get llmnet to
// read the rest of the disk for it.
func readable(path string) (string, error) {
	if path == "" {
		return "", errNotAllowed
	}
	resolved, err := resolve(path)
	if err != nil {
		return "", errNotAllowed
	}
	roots := AllowDirs
	if root, err := store.DefaultRoot(); err == nil {
		roots = append([]string{filepath.Join(root, "models")}, roots...)
	}
	for _, root := range roots {
		r, err := resolve(root)
		if err != nil {
			continue
		}
		if rel, err := filepath.Rel(r, resolved); err == nil && filepath.IsLocal(rel) {
			return resolved, nil
		}
	}
	return "", errNotAllowed
}

func resolve(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}
