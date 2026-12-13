package openface

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/pclarytx10/llmnet/internal/modelid"
)

func TestRealManifestTampering(t *testing.T) {
	cases := map[string]func(m *Manifest){
		"file digest": func(m *Manifest) { m.Files[5].SHA256 = strings.Repeat("a", 64) },
		"added file": func(m *Manifest) {
			m.Files = append(m.Files, FileEntry{Path: "evil.py", SHA256: strings.Repeat("b", 64)})
		},
		"revision":     func(m *Manifest) { m.Revision = "0000000000000000000000000000000000000000" },
		"repo":         func(m *Manifest) { m.RepoID = "mlx-community/Qwen2.5-0.5B-Instruct-4bit-evil" },
		"license":      func(m *Manifest) { m.License = "mit" },
		"infohash":     func(m *Manifest) { m.InfoHashV2 = strings.Repeat("c", 64) },
		"security":     func(m *Manifest) { m.Security.Status = "caution_pickle" },
		"bad v2 added": func(m *Manifest) { m.Attestations[0].SignatureV2Hex = strings.Repeat("00", 64) },
	}
	for name, mutate := range cases {
		m := loadFixture(t)
		mutate(m)
		if _, err := Verify(m, DefaultWitnesses, modelid.DefaultIgnore); err == nil {
			t.Errorf("%s: tampered manifest verified", name)
		}
	}
}

func TestEditorialFieldsAreNotSigned(t *testing.T) {
	m := loadFixture(t)
	m.Summary = "rewritten summary"
	m.Tier = 3
	if _, err := Verify(m, DefaultWitnesses, modelid.DefaultIgnore); err != nil {
		t.Fatalf("summary/tier change should not break the signature: %v", err)
	}
}

func TestUntrustedWitness(t *testing.T) {
	m := loadFixture(t)
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	if _, err := Verify(m, []Witness{{Name: "someone-else", PublicKey: other}}, nil); err == nil {
		t.Fatal("verified with no trusted witness")
	}
	if _, err := Verify(m, nil, nil); err == nil {
		t.Fatal("verified with an empty trust list")
	}
}

// A witness key copied into the attestation but with someone else's
// signature must not pass.
func TestForgedAttestation(t *testing.T) {
	m := loadFixture(t)
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	d, _ := m.CanonicalDigest()
	m.Attestations = []Attestation{{
		WitnessID:    "openface-epyc-datasets",
		PublicKeyHex: hex.EncodeToString(DefaultWitnesses[0].PublicKey),
		SignatureHex: hex.EncodeToString(ed25519.Sign(priv, d[:])),
		SignedAt:     time.Now(),
	}}
	if _, err := Verify(m, DefaultWitnesses, nil); err == nil {
		t.Fatal("forged attestation verified")
	}
}

// signV2 signs like OpenFace's Manifest.Sign.
func signV2(t *testing.T, m *Manifest, id string, priv ed25519.PrivateKey) {
	d, err := m.CanonicalDigest()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Second)
	msg := "openface-witness-v2\n" + id + "\n" + at.Format(time.RFC3339) + "\n" + hex.EncodeToString(d[:])
	m.Attestations = append(m.Attestations, Attestation{
		WitnessID:      id,
		PublicKeyHex:   hex.EncodeToString(priv.Public().(ed25519.PublicKey)),
		SignatureHex:   hex.EncodeToString(ed25519.Sign(priv, d[:])),
		SignatureV2Hex: hex.EncodeToString(ed25519.Sign(priv, []byte(msg))),
		SignedAt:       at,
	})
}

func TestV2SignatureAndPickleFlag(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	m := &Manifest{
		SchemaVersion: SchemaVersion, RepoID: "org/model", RepoType: "model",
		Revision: strings.Repeat("1", 40), CreatedAt: time.Now(),
		Files: []FileEntry{
			{Path: "model.safetensors", SHA256: strings.Repeat("a", 64)},
			{Path: "pytorch_model.bin", SHA256: strings.Repeat("b", 64)},
			{Path: ".git/HEAD", SHA256: strings.Repeat("c", 64)},
		},
	}
	signV2(t, m, "my-witness", priv)
	a, err := Verify(m, []Witness{{Name: "llmnet-witness-1", PublicKey: pub}}, modelid.DefaultIgnore)
	if err != nil {
		t.Fatal(err)
	}
	if a.SignatureType != "v2" || a.Witness != "llmnet-witness-1" || !a.Pickle || len(a.Files) != 2 {
		t.Fatalf("unexpected %+v", a)
	}
	// v2 binds witness_id: renaming it must break the attestation.
	m.Attestations[0].WitnessID = "renamed"
	if _, err := Verify(m, []Witness{{Name: "x", PublicKey: pub}}, nil); err == nil {
		t.Fatal("renamed v2 witness_id verified")
	}
}

func TestRejectsDatasetsAndUnknownSchema(t *testing.T) {
	m := loadFixture(t)
	m.RepoType = "dataset"
	if _, err := Verify(m, DefaultWitnesses, nil); err == nil {
		t.Error("dataset accepted")
	}
	m = loadFixture(t)
	m.SchemaVersion = "openface.manifest.v9"
	if _, err := Verify(m, DefaultWitnesses, nil); err == nil {
		t.Error("unknown schema accepted")
	}
}
