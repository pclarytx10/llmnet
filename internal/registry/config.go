package registry

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// The files that turn the registry on, in llmnet's config folder. The key
// being there is what requires approval, so a missing list allows nothing.
const (
	KeyFile  = "registry.pub"
	ListFile = "registry.json"
)

// Installed is the registry a machine is set to enforce. If Err is set, the
// list couldn't be used and no model is approved.
type Installed struct {
	List *List
	Err  error
}

// Load returns the registry configured in dir, or nil if there is none. It
// never falls back to "none" because something couldn't be read.
func Load(dir string) *Installed {
	key, err := read(filepath.Join(dir, KeyFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return &Installed{Err: fmt.Errorf("registry key: %w", err)}
	}
	b, err := read(filepath.Join(dir, ListFile))
	if err != nil {
		return &Installed{Err: fmt.Errorf("registry list: %w", err)}
	}
	l, err := Verify(b, key)
	return &Installed{List: l, Err: err}
}

func read(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxSize+1))
	if err == nil && len(b) > MaxSize {
		err = errors.New("file is too large")
	}
	return b, err
}

// ErrOlder is Use refusing to go back to an earlier list.
var ErrOlder = errors.New("that list is older than the one in use")

// Use puts a signed list into dir. key replaces the trusted public key; nil
// keeps the one there. Nothing is written unless the list verifies.
func Use(dir string, bundle, key []byte) (*List, error) {
	old, oldErr := read(filepath.Join(dir, KeyFile))
	if key == nil {
		if oldErr != nil {
			return nil, errors.New("no registry key is set; give one with --key")
		}
		key = old
	}
	l, err := Verify(bundle, key)
	if err != nil {
		return nil, err
	}
	// Versions are only comparable between lists signed with one key.
	if oldErr == nil && bytes.Equal(old, key) {
		if cur := Load(dir); cur != nil && cur.List != nil {
			b, _ := read(filepath.Join(dir, ListFile))
			if l.Version < cur.List.Version || (l.Version == cur.List.Version && !bytes.Equal(b, bundle)) {
				return nil, fmt.Errorf("%w: version %d, in use %d", ErrOlder, l.Version, cur.List.Version)
			}
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	// The list first: a key with no list would refuse everything.
	if err := write(filepath.Join(dir, ListFile), bundle); err != nil {
		return nil, err
	}
	return l, write(filepath.Join(dir, KeyFile), key)
}

// Off stops enforcing the registry in dir.
func Off(dir string) error {
	if err := os.Remove(filepath.Join(dir, KeyFile)); err != nil {
		return err
	}
	err := os.Remove(filepath.Join(dir, ListFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func write(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	// The umask must not decide this: in higher-security mode root writes the
	// file and the llmnet user reads it.
	if err := os.Chmod(tmp, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
