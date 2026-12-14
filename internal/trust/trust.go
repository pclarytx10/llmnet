// Package trust decides what may be installed: whose signatures count, and
// the limits the user's policy puts on top.
//
// It has four layers: the list built into the binary, the user's own
// additions (trust.json), the policy file (policy.toml) and, if one is set,
// an organization's registry of approved models. Anything that can't be read
// or understood stops installs rather than loosening them.
//
// A signed, updatable default list (design decision D4) is not built yet: it
// needs the llmnet-trust repository and the offline key to pin.
package trust

import (
	"bytes"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/pclarytx10/llmnet/internal/openface"
	"github.com/pclarytx10/llmnet/internal/registry"
	"github.com/pclarytx10/llmnet/internal/store"
)

//go:embed default.json
var defaultList []byte

// Witness is a witness key the user added.
type Witness struct {
	Name string `json:"name"`
	Key  string `json:"key"` // Ed25519 public key, hex
}

// Local is what the user adds to the built-in list, in trust.json.
type Local struct {
	Witnesses []Witness `json:"witnesses,omitempty"`
	Blocked   []string  `json:"blocked,omitempty"` // model IDs
}

// Rules is the list and policy in force.
type Rules struct {
	Witnesses []openface.Witness
	Blocked   []string // model IDs
	Licenses  []string // allowed license IDs; "*" allows any
	MinTier   string   // lowest tier that may be installed
	MaxBytes  int64    // largest model; 0 is no limit
	// MaxStoreBytes caps all installed models together, and MaxRate the
	// download speed in bytes a second. 0 is no limit.
	MaxStoreBytes int64
	MaxRate       int64
	// AllowUnconfirmed lets a mirror-attested model be requested when Hugging
	// Face gives no answer to compare with. A mismatch is always refused.
	AllowUnconfirmed bool
	// Registry, if set, limits models to an organization's approved list.
	Registry *registry.Installed
}

// ErrRefused wraps every refusal of a model by the rules.
var ErrRefused = errors.New("refused by the trust list or policy")

// Check reports why a verified model may not be installed.
func (r *Rules) Check(modelID, tier, license string, size int64) error {
	refuse := func(format string, a ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{ErrRefused}, a...)...)
	}
	if err := r.Allows(modelID); err != nil {
		return err
	}
	switch {
	case store.TierRank(tier) < store.TierRank(r.MinTier):
		return refuse("it is %s and the policy needs %s", tier, r.MinTier)
	case r.MaxBytes > 0 && size > r.MaxBytes:
		return refuse("it is %d bytes, over the policy's limit of %d", size, r.MaxBytes)
	case !slices.Contains(r.Licenses, "*") && !slices.ContainsFunc(r.Licenses, func(l string) bool { return strings.EqualFold(l, license) }):
		return refuse("license %q is not on the allowed list", license)
	}
	return nil
}

// Allows reports why a model may not be used at all: it is blocked, or a
// registry is in force and doesn't approve it. Unlike the policy's limits,
// this also applies to models already installed.
func (r *Rules) Allows(modelID string) error {
	switch {
	case slices.Contains(r.Blocked, modelID):
		return fmt.Errorf("%w: this model is blocked", ErrRefused)
	case r.Registry == nil:
		return nil
	case r.Registry.Err != nil:
		return fmt.Errorf("%w: no model is approved while the registry can't be read: %w", ErrRefused, r.Registry.Err)
	}
	if err := r.Registry.List.Approved(modelID, time.Now()); err != nil {
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}
	return nil
}

// ConfigDir is where trust.json and policy.toml live.
func ConfigDir() (string, error) {
	if d := os.Getenv("LLMNET_CONFIG"); d != "" {
		return d, nil
	}
	if store.SystemInstalled() {
		return store.SystemConfig, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "llmnet"), nil
}

// Load returns the rules in force, reading the user's files from dir.
func Load(dir string) (*Rules, error) {
	r, err := loadRules(dir)
	if errors.Is(err, fs.ErrPermission) {
		err = fmt.Errorf("%w (the daemon's user must be able to read it: chmod 644)", err)
	}
	return r, err
}

func loadRules(dir string) (*Rules, error) {
	var built struct {
		Version  int      `json:"version"`
		Licenses []string `json:"licenses"`
		Blocked  []string `json:"blocked"`
	}
	if err := strict(defaultList, &built); err != nil {
		return nil, fmt.Errorf("built-in trust list: %w", err)
	}
	r := &Rules{
		Witnesses: slices.Clone(openface.DefaultWitnesses),
		Blocked:   built.Blocked, Licenses: built.Licenses, MinTier: "mirror_attested",
	}
	local, err := ReadLocal(dir)
	if err != nil {
		return nil, err
	}
	for _, w := range local.Witnesses {
		key, err := openface.ParseKey(w.Key)
		if err != nil {
			return nil, fmt.Errorf("trust.json witness %q: %w", w.Name, err)
		}
		r.Witnesses = append(r.Witnesses, openface.Witness{Name: w.Name, PublicKey: key})
	}
	r.Blocked = append(r.Blocked, local.Blocked...)
	r.Registry = registry.Load(dir)
	if err := readPolicy(filepath.Join(dir, "policy.toml"), r); err != nil {
		return nil, fmt.Errorf("policy.toml: %w", err)
	}
	return r, nil
}

func strict(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(v)
}

// ReadLocal reads trust.json in dir; a missing file is an empty one.
func ReadLocal(dir string) (*Local, error) {
	l := &Local{}
	b, err := os.ReadFile(filepath.Join(dir, "trust.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	if err := strict(b, l); err != nil {
		return nil, fmt.Errorf("trust.json: %w", err)
	}
	return l, nil
}

// AddWitness, Remove and Block check their input and change l.
func (l *Local) AddWitness(name, key string) error {
	if name == "" || len(name) > 64 || strings.TrimFunc(name, func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.'
	}) != "" {
		return errors.New("a witness name is up to 64 letters, digits, dots, dashes or underscores")
	}
	if _, err := openface.ParseKey(key); err != nil {
		return err
	}
	l.RemoveWitness(name)
	l.Witnesses = append(l.Witnesses, Witness{Name: name, Key: key})
	return nil
}

// RemoveWitness reports whether there was one to remove.
func (l *Local) RemoveWitness(name string) bool {
	n := len(l.Witnesses)
	l.Witnesses = slices.DeleteFunc(l.Witnesses, func(w Witness) bool { return w.Name == name })
	return len(l.Witnesses) < n
}

// Block adds a model ID to the blocked models.
func (l *Local) Block(modelID string) error {
	if b, err := hex.DecodeString(modelID); err != nil || len(b) != 32 || modelID != strings.ToLower(modelID) {
		return errors.New("a model ID is 64 lowercase hex digits")
	}
	if !slices.Contains(l.Blocked, modelID) {
		l.Blocked = append(l.Blocked, modelID)
	}
	return nil
}

// Unblock reports whether the model was blocked.
func (l *Local) Unblock(modelID string) bool {
	n := len(l.Blocked)
	l.Blocked = slices.DeleteFunc(l.Blocked, func(id string) bool { return id == modelID })
	return len(l.Blocked) < n
}

// Write saves l as trust.json in dir.
func (l *Local) Write(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	p := filepath.Join(dir, "trust.json")
	if err := os.WriteFile(p+".tmp", append(b, '\n'), 0o644); err != nil {
		return err
	}
	// The umask must not decide this: in higher-security mode root writes the
	// file and the llmnet user reads it.
	if err := os.Chmod(p+".tmp", 0o644); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}
