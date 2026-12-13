// Package modelid computes llmnet model IDs.
//
// A model ID is the SHA-256 of a model's canonical file list: one line per
// file, "<sha256 hex>  <slash-separated relative path>\n", sorted by path.
// The per-file digests are the same ones an OMS bundle lists in its
// resources, so a model ID can be derived from either the files on disk or
// a verified signature bundle.
package modelid

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// File is one entry of a canonical file list.
type File struct {
	Path   string // slash-separated, relative to the model root
	SHA256 string // lowercase hex
	Size   int64
}

// DefaultIgnore lists paths skipped when hashing a model directory. It
// matches the model_signing defaults for git metadata and the signature
// file itself.
var DefaultIgnore = []string{".git", ".gitattributes", ".gitignore", ".github", "model.sig"}

// HashDir hashes every regular file under root, skipping ignored names at
// any depth. Symlinks are rejected: a model directory must not point
// outside itself.
func HashDir(root string, ignore []string) ([]File, error) {
	skip := map[string]bool{}
	for _, n := range ignore {
		skip[n] = true
	}
	var files []File
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		if skip[d.Name()] {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("symlink not allowed: %s", p)
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("not a regular file: %s", p)
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		sum, size, err := hashFile(p)
		if err != nil {
			return err
		}
		files = append(files, File{Path: filepath.ToSlash(rel), SHA256: sum, Size: size})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func hashFile(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// ID returns the model ID for a file list. The list is sorted first, so
// callers can pass digests in any order.
func ID(files []File) (string, error) {
	sorted := append([]File(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	h := sha256.New()
	for i, f := range sorted {
		if i > 0 && sorted[i-1].Path == f.Path {
			return "", fmt.Errorf("duplicate path %q", f.Path)
		}
		if err := checkPath(f.Path); err != nil {
			return "", err
		}
		if len(f.SHA256) != 64 || strings.ToLower(f.SHA256) != f.SHA256 {
			return "", fmt.Errorf("bad digest for %q", f.Path)
		}
		fmt.Fprintf(h, "%s  %s\n", f.SHA256, f.Path)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func checkPath(p string) error {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || strings.ContainsAny(p, "\n\x00") {
		return fmt.Errorf("bad path %q", p)
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("bad path %q", p)
		}
	}
	return nil
}
