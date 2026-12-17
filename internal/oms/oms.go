// Package oms verifies OpenSSF Model Signing (OMS) bundles.
//
// An OMS bundle is a Sigstore bundle whose DSSE envelope carries an in-toto
// statement with predicate type https://model_signing/signature/v1.0. The
// predicate lists every file of the model with its SHA-256.
//
// Phase 0 scope: key-based bundles (model_signing "sign key"), verified with
// the standard library. Keyless (Fulcio certificate + Rekor) verification
// will go through sigstore-go in Phase 1.
package oms

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/pclarytx10/llmnet/internal/modelid"
)

const (
	PayloadType   = "application/vnd.in-toto+json"
	PredicateType = "https://model_signing/signature/v1.0"
	StatementType = "https://in-toto.io/Statement/v1"
)

// Bundle is the subset of a Sigstore bundle that OMS uses.
type Bundle struct {
	MediaType            string          `json:"mediaType"`
	VerificationMaterial json.RawMessage `json:"verificationMaterial"`
	DSSEEnvelope         *Envelope       `json:"dsseEnvelope"`
}

// Envelope is a DSSE envelope. Payload and signatures are base64.
type Envelope struct {
	Payload     string      `json:"payload"`
	PayloadType string      `json:"payloadType"`
	Signatures  []Signature `json:"signatures"`
}

type Signature struct {
	Sig   string `json:"sig"`
	KeyID string `json:"keyid,omitempty"`
}

// Statement is an in-toto v1 statement with the OMS predicate.
type Statement struct {
	Type          string    `json:"_type"`
	Subject       []Subject `json:"subject"`
	PredicateType string    `json:"predicateType"`
	Predicate     Predicate `json:"predicate"`
}

type Subject struct {
	Name   string            `json:"name"`
	Digest map[string]string `json:"digest"`
}

type Predicate struct {
	Serialization json.RawMessage `json:"serialization"`
	Resources     []Resource      `json:"resources"`
}

type Resource struct {
	Name      string `json:"name"`
	Algorithm string `json:"algorithm"`
	Digest    string `json:"digest"`
}

// PAE is the DSSE v1 pre-authentication encoding.
func PAE(payloadType string, payload []byte) []byte {
	return []byte(fmt.Sprintf("DSSEv1 %d %s %d %s", len(payloadType), payloadType, len(payload), payload))
}

// ParsePublicKey reads a PEM-encoded PKIX public key (ECDSA P-256/384/521
// or Ed25519).
func ParsePublicKey(pemBytes []byte) (crypto.PublicKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("no PEM block in public key")
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	switch pub.(type) {
	case *ecdsa.PublicKey, ed25519.PublicKey:
		return pub, nil
	default:
		return nil, fmt.Errorf("unsupported key type %T", pub)
	}
}

func verifySig(pub crypto.PublicKey, msg, sig []byte) bool {
	switch k := pub.(type) {
	case ed25519.PublicKey:
		return ed25519.Verify(k, msg, sig)
	case *ecdsa.PublicKey:
		var digest []byte
		switch k.Curve {
		case elliptic.P256():
			d := sha256.Sum256(msg)
			digest = d[:]
		case elliptic.P384():
			d := sha512.Sum384(msg)
			digest = d[:]
		case elliptic.P521():
			d := sha512.Sum512(msg)
			digest = d[:]
		default:
			return false
		}
		return ecdsa.VerifyASN1(k, digest, sig)
	}
	return false
}

// VerifyWithKey checks the bundle's DSSE signature against pub and returns
// the signed statement. Nothing in the statement may be trusted unless this
// returns no error.
func VerifyWithKey(bundleJSON []byte, pub crypto.PublicKey) (*Statement, error) {
	payload, err := VerifyEnvelope(bundleJSON, pub)
	if err != nil {
		return nil, err
	}
	return parseStatement(payload)
}

// VerifyEnvelope checks the bundle's DSSE signature against pub and returns
// the signed in-toto payload. The caller must check its predicate type.
func VerifyEnvelope(bundleJSON []byte, pub crypto.PublicKey) ([]byte, error) {
	var b Bundle
	if err := json.Unmarshal(bundleJSON, &b); err != nil {
		return nil, fmt.Errorf("parse bundle: %w", err)
	}
	if !strings.HasPrefix(b.MediaType, "application/vnd.dev.sigstore.bundle") {
		return nil, fmt.Errorf("not a sigstore bundle: %q", b.MediaType)
	}
	env := b.DSSEEnvelope
	if env == nil {
		return nil, errors.New("bundle has no DSSE envelope")
	}
	if env.PayloadType != PayloadType {
		return nil, fmt.Errorf("unexpected payload type %q", env.PayloadType)
	}
	payload, err := base64.StdEncoding.DecodeString(env.Payload)
	if err != nil {
		return nil, fmt.Errorf("decode payload: %w", err)
	}
	if len(env.Signatures) != 1 {
		return nil, fmt.Errorf("expected exactly one signature, got %d", len(env.Signatures))
	}
	sig, err := base64.StdEncoding.DecodeString(env.Signatures[0].Sig)
	if err != nil {
		return nil, fmt.Errorf("decode signature: %w", err)
	}
	if !verifySig(pub, PAE(env.PayloadType, payload), sig) {
		return nil, errors.New("signature does not verify")
	}
	return payload, nil
}

// parseStatement decodes a signed in-toto payload and checks that it is an
// OMS model-signing statement.
func parseStatement(payload []byte) (*Statement, error) {
	var st Statement
	if err := json.Unmarshal(payload, &st); err != nil {
		return nil, fmt.Errorf("parse statement: %w", err)
	}
	if st.Type != StatementType {
		return nil, fmt.Errorf("unexpected statement type %q", st.Type)
	}
	if st.PredicateType != PredicateType {
		return nil, fmt.Errorf("unexpected predicate type %q", st.PredicateType)
	}
	return &st, nil
}

// Files converts the signed resources into a canonical file list.
func (s *Statement) Files() ([]modelid.File, error) {
	files := make([]modelid.File, 0, len(s.Predicate.Resources))
	for _, r := range s.Predicate.Resources {
		if r.Algorithm != "sha256" {
			return nil, fmt.Errorf("resource %q: unsupported algorithm %q", r.Name, r.Algorithm)
		}
		files = append(files, modelid.File{Path: r.Name, SHA256: strings.ToLower(r.Digest)})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	if len(files) == 0 {
		return nil, errors.New("statement lists no resources")
	}
	if err := s.checkSubject(files); err != nil {
		return nil, err
	}
	return files, nil
}

// checkSubject confirms the statement's single subject digest. OMS computes
// it as SHA-256 over the raw bytes of every resource digest, concatenated
// in path order (checked against model_signing 1.1.1).
func (s *Statement) checkSubject(files []modelid.File) error {
	if len(s.Subject) != 1 {
		return fmt.Errorf("expected one subject, got %d", len(s.Subject))
	}
	h := sha256.New()
	for _, f := range files {
		raw, err := hex.DecodeString(f.SHA256)
		if err != nil || len(raw) != sha256.Size {
			return fmt.Errorf("resource %q: bad digest", f.Path)
		}
		h.Write(raw)
	}
	if got, want := hex.EncodeToString(h.Sum(nil)), strings.ToLower(s.Subject[0].Digest["sha256"]); got != want {
		return fmt.Errorf("subject digest %s does not match resources (%s)", want, got)
	}
	return nil
}

// CheckFiles requires the files on disk to match the signed list exactly:
// same paths, same digests, nothing missing and nothing extra.
func CheckFiles(signed, onDisk []modelid.File) error {
	want := map[string]string{}
	for _, f := range signed {
		want[f.Path] = f.SHA256
	}
	var problems []string
	seen := map[string]bool{}
	for _, f := range onDisk {
		seen[f.Path] = true
		d, ok := want[f.Path]
		switch {
		case !ok:
			problems = append(problems, "unsigned file: "+f.Path)
		case d != f.SHA256:
			problems = append(problems, "digest mismatch: "+f.Path)
		}
	}
	for _, f := range signed {
		if !seen[f.Path] {
			problems = append(problems, "missing file: "+f.Path)
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}
