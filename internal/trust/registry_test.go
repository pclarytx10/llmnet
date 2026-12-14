package trust

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pclarytx10/llmnet/internal/registry"
)

func TestRegistry(t *testing.T) {
	dir := t.TempDir()
	private, public, err := registry.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	key, err := registry.ParsePrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	bundle, err := registry.Sign(&registry.List{Version: 1, Issued: now, Expires: now.Add(time.Hour),
		Models: []registry.Model{{ModelID: id, ApprovedOn: now}}}, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Use(dir, bundle, public); err != nil {
		t.Fatal(err)
	}
	other := "00" + id[2:]
	r, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Check(id, "mirror_attested", "mit", 1); err != nil {
		t.Error(err)
	}
	if err := r.Check(other, "mirror_attested", "mit", 1); !errors.Is(err, ErrRefused) {
		t.Error("unlisted:", err)
	}
	// Approval doesn't skip the policy.
	if err := r.Check(id, "mirror_attested", "other", 1); !errors.Is(err, ErrRefused) {
		t.Error("license:", err)
	}
	if err := os.Remove(filepath.Join(dir, registry.ListFile)); err != nil {
		t.Fatal(err)
	}
	if r, err = Load(dir); err != nil {
		t.Fatal(err)
	}
	if err := r.Allows(id); !errors.Is(err, ErrRefused) {
		t.Error("with no list:", err)
	}
}
