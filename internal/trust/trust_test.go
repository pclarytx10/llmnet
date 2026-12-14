package trust

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const id = "05c9112050c0196bcbd4b4b07d55f15e29496f8ed8ae12d6af222f28cb12ef74"

func load(t *testing.T, policy string) (*Rules, error) {
	dir := t.TempDir()
	if policy != "" {
		if err := os.WriteFile(filepath.Join(dir, "policy.toml"), []byte(policy), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return Load(dir)
}

func TestDefaults(t *testing.T) {
	r, err := load(t, "")
	if err != nil || len(r.Witnesses) != 2 || r.MinTier != "mirror_attested" {
		t.Fatal(r, err)
	}
	if err := r.Check(id, "mirror_attested", "Apache-2.0", 1<<40); err != nil {
		t.Fatal(err)
	}
	for _, license := range []string{"llama3.1", "gemma"} {
		if err := r.Check(id, "mirror_attested", license, 1); err != nil {
			t.Error(err)
		}
	}
	for _, license := range []string{"other", "unknown", "cc-by-nc-4.0", ""} {
		if err := r.Check(id, "mirror_attested", license, 1); !errors.Is(err, ErrRefused) {
			t.Errorf("license %q: %v", license, err)
		}
	}
	if err := r.Check(id, "unverified", "mit", 1); !errors.Is(err, ErrRefused) {
		t.Error("unverified allowed")
	}
}

func TestPolicy(t *testing.T) {
	r, err := load(t, "# comment\nmin_tier = \"publisher_signed\"\nmax_size_gb = 1.5 # small\nlicenses = [\"*\",]\n")
	if err != nil || r.MaxBytes != 1_500_000_000 {
		t.Fatal(r, err)
	}
	if r.Check(id, "mirror_attested", "mit", 1) == nil || r.Check(id, "publisher_signed", "x", 2e9) == nil {
		t.Fatal("limits not applied")
	}
	if err := r.Check(id, "publisher_signed", "anything", 1); err != nil {
		t.Fatal(err)
	}
	if r, err = load(t, "licenses = []\n"); err != nil || r.Check(id, "mirror_attested", "mit", 1) == nil {
		t.Fatal("an empty list allows nothing", err)
	}
	// Anything not understood must stop installs, not be skipped.
	for _, bad := range []string{
		"[agents]\n", "max_size = 1\n", "max_size_gb = -1\n", "max_size_gb = nan\n", "max_size_gb = 0\n",
		"min_tier = \"unverified\"\n", "min_tier = publisher_signed\n", "licenses = [\n\"mit\"\n]\n",
		"licenses = [mit]\n", "max_size_gb = 1\nmax_size_gb = 2\n",
	} {
		if _, err := load(t, bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestLocal(t *testing.T) {
	dir := t.TempDir()
	l, err := ReadLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("ab", 32)
	if err := l.AddWitness("mine", key); err != nil {
		t.Fatal(err)
	}
	if l.AddWitness("bad name", key) == nil || l.AddWitness("x", "zz") == nil || l.Block("nope") == nil {
		t.Fatal("bad input accepted")
	}
	if err := l.Block(id); err != nil {
		t.Fatal(err)
	}
	if err := l.Write(dir); err != nil {
		t.Fatal(err)
	}
	r, err := Load(dir)
	if err != nil || len(r.Witnesses) != 3 || r.Check(id, "mirror_attested", "mit", 1) == nil {
		t.Fatal(r, err)
	}
	if !l.RemoveWitness("mine") || !l.Unblock(id) || l.Unblock(id) {
		t.Fatal("remove")
	}
	os.WriteFile(filepath.Join(dir, "trust.json"), []byte(`{"blokced":[]}`), 0o600)
	if _, err := Load(dir); err == nil {
		t.Fatal("misspelt field accepted")
	}
}

func TestAllowUnconfirmedUpstream(t *testing.T) {
	for policy, want := range map[string]bool{"": false, "allow_unconfirmed_upstream = false\n": false, "allow_unconfirmed_upstream = true\n": true} {
		if r, err := load(t, policy); err != nil || r.AllowUnconfirmed != want {
			t.Errorf("%q: %v, %v", policy, r, err)
		}
	}
	if _, err := load(t, "allow_unconfirmed_upstream = yes\n"); err == nil {
		t.Error("accepted a value that isn't true or false")
	}
}
