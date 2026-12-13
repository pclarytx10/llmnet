package openface

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/pclarytx10/llmnet/internal/modelid"
)

// Witness is a key the user trusts to attest OpenFace manifests.
type Witness struct {
	Name      string
	PublicKey ed25519.PublicKey
}

// DefaultWitnesses are OpenFace's two pinned witness keys, as published in
// openface-ai/openface witness.go. A user's trust list decides whether they
// count; they are offered as a convenience, not trusted implicitly.
var DefaultWitnesses = []Witness{
	mustWitness("openface-epyc-datasets", "1040fc46439a75614f4efeda20008ee3774a859080b1646e64fa0580fd636e71"),
	mustWitness("openface-witness-1", "61c4c7ba48d414f6a3b191271d2e08e8ab2bfb9a7b22bc3e12c047838c0c0837"),
}

func mustWitness(name, hexKey string) Witness {
	k, err := ParseKey(hexKey)
	if err != nil {
		panic(err)
	}
	return Witness{Name: name, PublicKey: k}
}

// ParseKey parses a hex Ed25519 public key.
func ParseKey(hexKey string) (ed25519.PublicKey, error) {
	b, err := hex.DecodeString(strings.TrimSpace(hexKey))
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("bad Ed25519 public key %q", hexKey)
	}
	return ed25519.PublicKey(b), nil
}

// maxAttestations bounds signature checks per manifest, as OpenFace does.
const maxAttestations = 32

// Attested is the typed result of a successful verification. Every field
// is covered by the witness signature, except Witness and the derived
// ModelID.
type Attested struct {
	Tier          string         `json:"tier"` // always "mirror_attested"
	ModelID       string         `json:"model_id"`
	RepoID        string         `json:"repo_id"`
	Revision      string         `json:"revision"`
	Upstream      string         `json:"upstream"` // hf://repo@revision
	License       string         `json:"license,omitempty"`
	Witness       string         `json:"witness"`        // name from the user's trust list, never the manifest's claim
	SignatureType string         `json:"signature_type"` // "v2" binds witness_id and signed_at; "v1" signs the digest only
	SignedAt      time.Time      `json:"signed_at"`
	InfoHashV2    string         `json:"infohash_v2"`
	Files         []modelid.File `json:"files"`
	Pickle        bool           `json:"pickle"` // true if any file has a pickle extension; llmnet refuses to install these
}

// Verify checks the manifest's attestations against trusted witnesses and
// returns the model at the mirror-attested tier. ignore lists file names
// llmnet leaves out of a model ID (modelid.DefaultIgnore), so IDs match
// those computed from OMS bundles and from files on disk.
func Verify(m *Manifest, trusted []Witness, ignore []string) (*Attested, error) {
	if m.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("unsupported manifest schema %q", m.SchemaVersion)
	}
	if m.RepoType != "model" {
		return nil, fmt.Errorf("manifest is a %q, not a model", m.RepoType)
	}
	if len(trusted) == 0 {
		return nil, errors.New("no trusted witnesses configured")
	}
	digest, err := m.CanonicalDigest()
	if err != nil {
		return nil, err
	}

	var witness Witness
	var att *Attestation
	var sigType string
	n := len(m.Attestations)
	if n > maxAttestations {
		n = maxAttestations
	}
	for i := 0; i < n && att == nil; i++ {
		a := m.Attestations[i]
		key, err := ParseKey(a.PublicKeyHex)
		if err != nil {
			continue
		}
		for _, w := range trusted {
			if !w.PublicKey.Equal(key) {
				continue
			}
			if t, ok := checkAttestation(a, key, digest); ok {
				witness, att, sigType = w, &m.Attestations[i], t
			}
			break
		}
	}
	if att == nil {
		return nil, errors.New("no valid signature from a trusted witness")
	}

	skip := map[string]bool{}
	for _, n := range ignore {
		skip[n] = true
	}
	var files []modelid.File
	pickle := false
	for _, f := range m.Files {
		if ignored(f.Path, skip) {
			continue
		}
		files = append(files, modelid.File{Path: f.Path, SHA256: strings.ToLower(f.SHA256), Size: f.SizeBytes})
		if isPickle(f.Path) {
			pickle = true
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	id, err := modelid.ID(files)
	if err != nil {
		return nil, fmt.Errorf("signed file list: %w", err)
	}
	return &Attested{
		Tier:          "mirror_attested",
		ModelID:       id,
		RepoID:        m.RepoID,
		Revision:      m.Revision,
		Upstream:      "hf://" + m.RepoID + "@" + m.Revision,
		License:       m.License,
		Witness:       witness.Name,
		SignatureType: sigType,
		SignedAt:      att.SignedAt.UTC(),
		InfoHashV2:    m.InfoHashV2,
		Files:         files,
		Pickle:        pickle,
	}, nil
}

// checkAttestation verifies the v1 signature over the digest, and the v2
// domain-separated signature when present. A present but invalid v2
// signature fails the attestation, as in OpenFace.
func checkAttestation(a Attestation, key ed25519.PublicKey, digest [32]byte) (string, bool) {
	sig, err := hex.DecodeString(strings.TrimSpace(a.SignatureHex))
	if err != nil || len(sig) != ed25519.SignatureSize || !ed25519.Verify(key, digest[:], sig) {
		return "", false
	}
	v2 := strings.TrimSpace(a.SignatureV2Hex)
	if v2 == "" {
		return "v1", true
	}
	sig2, err := hex.DecodeString(v2)
	if err != nil || len(sig2) != ed25519.SignatureSize {
		return "", false
	}
	if strings.ContainsAny(a.WitnessID, "\r\n\x00") || a.SignedAt.IsZero() {
		return "", false
	}
	msg := "openface-witness-v2\n" + a.WitnessID + "\n" +
		a.SignedAt.UTC().Truncate(time.Second).Format(time.RFC3339) + "\n" + hex.EncodeToString(digest[:])
	if !ed25519.Verify(key, []byte(msg), sig2) {
		return "", false
	}
	return "v2", true
}

func ignored(path string, skip map[string]bool) bool {
	for _, part := range strings.Split(path, "/") {
		if skip[part] {
			return true
		}
	}
	return false
}

var pickleExt = []string{".bin", ".pt", ".pth", ".pkl", ".pickle", ".ckpt", ".joblib", ".npy", ".npz"}

func isPickle(p string) bool {
	l := strings.ToLower(p)
	for _, e := range pickleExt {
		if strings.HasSuffix(l, e) {
			return true
		}
	}
	return false
}
