// Package store is the last step of the install pipeline: it moves verified
// files out of quarantine into a read-only model store.
//
// Install never trusts an earlier check. It moves each listed file into a
// private staging directory, hashes it there, and only then promotes the
// directory, so a file swapped in quarantine after verification is caught.
// It also enforces a file-format allowlist (no pickle, no Python code) and
// checks safetensors and GGUF headers before anything becomes visible.
//
// Layout under the store root:
//
//	models/<model ID>/...     read-only model files, as ordinary files
//	receipts/<model ID>.json  what was verified, how, and when
//	staging/                  private work area; never read by tools
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/pclarytx10/llmnet/internal/modelid"
	"github.com/pclarytx10/llmnet/internal/oms"
)

// Receipt records how an installed model was verified. It is written by
// the store only, from already verified data.
type Receipt struct {
	ModelID     string         `json:"model_id"`
	Tier        string         `json:"tier"`   // publisher_signed or mirror_attested
	Source      string         `json:"source"` // "oms" or "openface"
	Name        string         `json:"name,omitempty"`
	Revision    string         `json:"revision,omitempty"`
	Upstream    string         `json:"upstream,omitempty"`
	Signer      string         `json:"signer"` // publisher identity or witness name, from the user's trust list
	License     string         `json:"license,omitempty"`
	Files       []modelid.File `json:"files"`
	SizeBytes   int64          `json:"size_bytes"`
	InstalledAt time.Time      `json:"installed_at"`
	// Signatures lists every verified signature over these files, oldest
	// first. Tier, Source and Signer above reflect the strongest one.
	Signatures []SignatureRecord `json:"signatures,omitempty"`
}

// SignatureRecord is one verified signature over an installed model.
type SignatureRecord struct {
	Tier       string    `json:"tier"`
	Source     string    `json:"source"`
	Signer     string    `json:"signer"`
	VerifiedAt time.Time `json:"verified_at"`
}

// TierRank orders trust tiers; higher is stronger.
func TierRank(tier string) int {
	switch tier {
	case "publisher_signed":
		return 2
	case "mirror_attested":
		return 1
	}
	return 0
}

// ErrNotUpgraded is returned when a model is already installed with an
// equal or stronger signature.
var ErrNotUpgraded = errors.New("already installed with an equal or stronger signature")

// AddSignature records a new verified signature for an installed model,
// after re-hashing the installed files against r.Files. If the new
// signature is a stronger tier, the model moves up to it without a new
// download. It returns ErrNotUpgraded if the tier did not rise (the
// signature is still recorded).
func (s *Store) AddSignature(r Receipt) (*Receipt, error) {
	_, cur, err := s.Path(r.ModelID)
	if err != nil {
		return nil, err
	}
	id, err := modelid.ID(r.Files)
	if err != nil || id != r.ModelID {
		return nil, fmt.Errorf("signature's file list does not match model %s", r.ModelID)
	}
	if err := s.Verify(r.ModelID); err != nil {
		return nil, fmt.Errorf("installed files changed: %w", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	for _, sig := range cur.Signatures {
		if sig.Source == r.Source && sig.Signer == r.Signer {
			return cur, ErrNotUpgraded
		}
	}
	cur.Signatures = append(cur.Signatures, SignatureRecord{r.Tier, r.Source, r.Signer, now})
	upgraded := TierRank(r.Tier) > TierRank(cur.Tier)
	if upgraded {
		cur.Tier, cur.Source, cur.Signer = r.Tier, r.Source, r.Signer
		if r.Name != "" {
			cur.Name = r.Name
		}
		if r.License != "" {
			cur.License = r.License
		}
	}
	if err := writeJSONAtomic(s.receiptPath(r.ModelID), cur); err != nil {
		return nil, err
	}
	if !upgraded {
		return cur, ErrNotUpgraded
	}
	return cur, nil
}

// ErrAlreadyInstalled is returned, with the path, when the model ID is
// already in the store.
var ErrAlreadyInstalled = errors.New("model already installed")

type Store struct{ Root string }

// Parse checks each staged weight and JSON file. The llmnet binary sets it
// to run CheckHeader in a sandboxed process.
var Parse = CheckHeader

// DefaultRoot is $LLMNET_STORE, or ~/.local/share/llmnet.
func DefaultRoot() (string, error) {
	if r := os.Getenv("LLMNET_STORE"); r != "" {
		return r, nil
	}
	if SystemInstalled() {
		return SystemRoot, nil
	}
	return userRoot()
}

// UserRoot is the store under the user's home, whatever the mode: where a
// client keeps what it may write, such as the cached catalog.
func UserRoot() (string, error) {
	if r := os.Getenv("LLMNET_STORE"); r != "" {
		return r, nil
	}
	return userRoot()
}

func userRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "llmnet"), nil
}

// Open creates the store directories if needed.
func Open(root string) (*Store, error) {
	for _, d := range []string{"models", "receipts", "staging"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			return nil, err
		}
	}
	os.Chmod(filepath.Join(root, "staging"), 0o700)
	return &Store{Root: root}, nil
}

func (s *Store) modelDir(id string) string    { return filepath.Join(s.Root, "models", id) }
func (s *Store) receiptPath(id string) string { return filepath.Join(s.Root, "receipts", id+".json") }

// Install promotes the files listed in r from srcDir (quarantine) into the
// store. r.Files must come from a verified signature; r.ModelID must be
// their model ID.
func (s *Store) Install(srcDir string, r Receipt) (string, error) {
	if len(r.Files) == 0 {
		return "", errors.New("receipt lists no files")
	}
	id, err := modelid.ID(r.Files)
	if err != nil {
		return "", err
	}
	if id != r.ModelID {
		return "", fmt.Errorf("model ID %s does not match its file list (%s)", r.ModelID, id)
	}
	final := s.modelDir(id)
	if _, err := os.Stat(final); err == nil {
		return final, ErrAlreadyInstalled
	}
	if err := CheckFormats(r.Files); err != nil {
		return "", err
	}

	stage, err := os.MkdirTemp(filepath.Join(s.Root, "staging"), id[:16]+"-")
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		if !ok {
			makeWritable(stage)
			os.RemoveAll(stage)
		}
	}()

	for _, f := range r.Files {
		src := filepath.Join(srcDir, filepath.FromSlash(f.Path))
		st, err := os.Lstat(src)
		if err != nil {
			return "", fmt.Errorf("missing file %s: %w", f.Path, err)
		}
		if !st.Mode().IsRegular() {
			return "", fmt.Errorf("%s is not a regular file", f.Path)
		}
		dst := filepath.Join(stage, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", err
		}
		if err := move(src, dst); err != nil {
			return "", fmt.Errorf("move %s: %w", f.Path, err)
		}
	}

	// Re-hash what is now in the private staging area. This is the check
	// that counts: whatever happened in quarantine, these are the bytes
	// that will be installed.
	staged, err := modelid.HashDir(stage, nil)
	if err != nil {
		return "", err
	}
	if err := oms.CheckFiles(r.Files, staged); err != nil {
		return "", fmt.Errorf("staged files do not match the signature: %w", err)
	}
	var size int64
	for _, f := range staged {
		size += f.Size
		if err := Parse(filepath.Join(stage, filepath.FromSlash(f.Path))); err != nil {
			return "", fmt.Errorf("%s: %w", f.Path, err)
		}
	}

	s.share(stage, staged)

	// Lock everything but the top directory, move it into place, then lock
	// the top directory (renaming a directory needs write access to it).
	if err := makeReadOnly(stage, false); err != nil {
		return "", err
	}
	if err := os.Rename(stage, final); err != nil {
		return "", err
	}
	ok = true
	if err := os.Chmod(final, 0o555); err != nil {
		return final, err
	}

	r.Files = staged
	r.SizeBytes = size
	r.InstalledAt = time.Now().UTC().Truncate(time.Second)
	r.Signatures = []SignatureRecord{{r.Tier, r.Source, r.Signer, r.InstalledAt}}
	if err := writeJSONAtomic(s.receiptPath(id), r); err != nil {
		return final, fmt.Errorf("installed, but writing the receipt failed: %w", err)
	}
	return final, nil
}

// List returns the receipts of installed models, newest first.
func (s *Store) List() ([]Receipt, error) {
	entries, err := os.ReadDir(filepath.Join(s.Root, "receipts"))
	if err != nil {
		return nil, err
	}
	var out []Receipt
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		r, err := s.readReceipt(strings.TrimSuffix(e.Name(), ".json"))
		if err != nil {
			continue
		}
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].InstalledAt.After(out[j].InstalledAt) })
	return out, nil
}

// Path returns an installed model's directory and receipt.
func (s *Store) Path(id string) (string, *Receipt, error) {
	if len(id) != 64 || strings.Trim(id, "0123456789abcdef") != "" {
		return "", nil, fmt.Errorf("bad model ID %q", id)
	}
	r, err := s.readReceipt(id)
	if err != nil {
		return "", nil, fmt.Errorf("model %s is not installed", id)
	}
	return s.modelDir(id), r, nil
}

// Remove deletes an installed model. The receipt goes first, so a model whose
// removal was interrupted is never listed or handed out half deleted; running
// Remove again clears what is left.
func (s *Store) Remove(id string) error {
	if len(id) != 64 || strings.Trim(id, "0123456789abcdef") != "" {
		return fmt.Errorf("bad model ID %q", id)
	}
	if err := os.Remove(s.receiptPath(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	dir := s.modelDir(id)
	makeWritable(dir)
	return os.RemoveAll(dir)
}

// Verify re-hashes an installed model against its receipt.
func (s *Store) Verify(id string) error {
	dir, r, err := s.Path(id)
	if err != nil {
		return err
	}
	return VerifyDir(dir, r)
}

// VerifyDir re-hashes the files in dir against a receipt.
func VerifyDir(dir string, r *Receipt) error {
	files, err := modelid.HashDir(dir, nil)
	if err != nil {
		return err
	}
	return oms.CheckFiles(r.Files, files)
}

func (s *Store) readReceipt(id string) (*Receipt, error) {
	b, err := os.ReadFile(s.receiptPath(id))
	if err != nil {
		return nil, err
	}
	var r Receipt
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	if r.ModelID != id {
		return nil, fmt.Errorf("receipt %s names model %s", id, r.ModelID)
	}
	return &r, nil
}

// move renames src to dst, or copies when they are on different
// filesystems.
func move(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Remove(src)
}

func makeReadOnly(root string, includeRoot bool) error {
	// Files first, then directories bottom-up, so the walk can still read.
	var dirs []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, p)
			return nil
		}
		return os.Chmod(p, 0o444)
	})
	if err != nil {
		return err
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if dirs[i] == root && !includeRoot {
			continue
		}
		if err := os.Chmod(dirs[i], 0o555); err != nil {
			return err
		}
	}
	return nil
}

func makeWritable(root string) {
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			os.Chmod(p, 0o755)
		}
		return nil
	})
}

func writeJSONAtomic(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
