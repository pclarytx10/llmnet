// Package registry is an organization's list of approved models: the source
// file its reviewers edit, and the signed copy its machines enforce. See
// docs/registry.md.
package registry

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/pclarytx10/llmnet/internal/oms"
)

// PredicateType marks a signed list, so it can't pass as a model signature.
const PredicateType = "https://github.com/pclarytx10/llmnet/approved-models/v1"

const bundleType = "application/vnd.dev.sigstore.bundle.v0.3+json"

// MaxSize bounds a source or signed file.
const MaxSize = 4 << 20

// Model is one approval.
type Model struct {
	ModelID    string     `json:"model_id"`
	Name       string     `json:"name,omitempty"`
	ApprovedBy string     `json:"approved_by,omitempty"`
	ApprovedOn time.Time  `json:"approved_on"`
	Note       string     `json:"note,omitempty"`
	Until      *time.Time `json:"until,omitempty"` // this approval ends then
}

// List is the approved models. Version only goes up; Issued and Expires are
// set when it is signed.
type List struct {
	Version int       `json:"version"`
	Issued  time.Time `json:"issued"`
	Expires time.Time `json:"expires"`
	Models  []Model   `json:"models"`
}

// Find returns the approval for a model ID, or nil.
func (l *List) Find(modelID string) *Model {
	for i := range l.Models {
		if l.Models[i].ModelID == modelID {
			return &l.Models[i]
		}
	}
	return nil
}

// Add records an approval, replacing an earlier one of the same model.
func (l *List) Add(m Model) error {
	if err := m.check(); err != nil {
		return err
	}
	if old := l.Find(m.ModelID); old != nil {
		*old = m
		return nil
	}
	l.Models = append(l.Models, m)
	return nil
}

// Remove reports whether there was an approval to remove.
func (l *List) Remove(modelID string) bool {
	n := len(l.Models)
	l.Models = slices.DeleteFunc(l.Models, func(m Model) bool { return m.ModelID == modelID })
	return len(l.Models) < n
}

// Approved reports why modelID isn't approved at now.
func (l *List) Approved(modelID string, now time.Time) error {
	if !now.Before(l.Expires) {
		return fmt.Errorf("the registry list expired on %s", l.Expires.Format(time.DateOnly))
	}
	m := l.Find(modelID)
	switch {
	case m == nil:
		return errors.New("this model is not in the registry")
	case m.Until != nil && !now.Before(*m.Until):
		return fmt.Errorf("this model's approval ended on %s", m.Until.Format(time.DateOnly))
	}
	return nil
}

// Entries are shown in terminals, so nothing in one may steer a terminal.
func (m Model) check() error {
	if !IsModelID(m.ModelID) {
		return errors.New("a model ID is 64 lowercase hex digits")
	}
	for _, s := range []string{m.Name, m.ApprovedBy, m.Note} {
		if len(s) > 500 || strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) {
			return errors.New("a name, approver or note is up to 500 printable characters")
		}
	}
	return nil
}

// IsModelID reports whether s looks like a model ID.
func IsModelID(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == sha256.Size && s == strings.ToLower(s)
}

func (l *List) check() error {
	seen := map[string]bool{}
	for _, m := range l.Models {
		if err := m.check(); err != nil {
			return err
		}
		if seen[m.ModelID] {
			return fmt.Errorf("model %s is listed twice", m.ModelID)
		}
		seen[m.ModelID] = true
	}
	return nil
}

// Parse reads a source file, refusing anything it doesn't understand.
func Parse(b []byte) (*List, error) {
	l := &List{}
	if err := strict(b, l); err != nil {
		return nil, err
	}
	return l, l.check()
}

func strict(b []byte, v any) error {
	if len(b) > MaxSize {
		return errors.New("the list is too large")
	}
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.More() {
		return errors.New("there is more after the list")
	}
	return nil
}

type statement struct {
	Type          string        `json:"_type"`
	Subject       []oms.Subject `json:"subject"`
	PredicateType string        `json:"predicateType"`
	Predicate     *List         `json:"predicate"`
}

// Sign returns l as a signed bundle.
func Sign(l *List, key crypto.Signer) ([]byte, error) {
	if err := l.check(); err != nil {
		return nil, err
	}
	if l.Version < 1 || !l.Issued.Before(l.Expires) {
		return nil, errors.New("a signed list needs a version and an expiry after its issue date")
	}
	ids := make([]string, len(l.Models))
	for i, m := range l.Models {
		ids[i] = m.ModelID
	}
	slices.Sort(ids)
	sum := sha256.Sum256([]byte(strings.Join(ids, "\n")))
	payload, err := json.Marshal(statement{Type: oms.StatementType, PredicateType: PredicateType, Predicate: l,
		Subject: []oms.Subject{{Name: "approved-models", Digest: map[string]string{"sha256": hex.EncodeToString(sum[:])}}}})
	if err != nil {
		return nil, err
	}
	sig, err := sign(key, oms.PAE(oms.PayloadType, payload))
	if err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(oms.Bundle{
		MediaType:            bundleType,
		VerificationMaterial: json.RawMessage(`{"publicKey":{}}`),
		DSSEEnvelope: &oms.Envelope{Payload: base64.StdEncoding.EncodeToString(payload), PayloadType: oms.PayloadType,
			Signatures: []oms.Signature{{Sig: base64.StdEncoding.EncodeToString(sig)}}},
	}, "", "  ")
	if err != nil {
		return nil, err
	}
	if len(b) > MaxSize {
		return nil, errors.New("the list is too large")
	}
	return append(b, '\n'), nil
}

// Verify checks a signed bundle against the public key and returns its list.
// It doesn't check the expiry: Approved does, each time it is asked.
func Verify(bundle []byte, publicKeyPEM []byte) (*List, error) {
	if len(bundle) > MaxSize {
		return nil, errors.New("the list is too large")
	}
	pub, err := oms.ParsePublicKey(publicKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("registry key: %w", err)
	}
	payload, err := oms.VerifyEnvelope(bundle, pub)
	if err != nil {
		return nil, fmt.Errorf("registry list: %w", err)
	}
	var st statement
	if err := strict(payload, &st); err != nil {
		return nil, fmt.Errorf("registry list: %w", err)
	}
	l := st.Predicate
	if st.Type != oms.StatementType || st.PredicateType != PredicateType || l == nil || l.Version < 1 {
		return nil, errors.New("registry list: not a list of approved models")
	}
	if err := l.check(); err != nil {
		return nil, fmt.Errorf("registry list: %w", err)
	}
	return l, nil
}

func sign(key crypto.Signer, msg []byte) ([]byte, error) {
	var digest []byte
	var opts crypto.SignerOpts
	switch k := key.Public().(type) {
	case ed25519.PublicKey:
		return key.Sign(rand.Reader, msg, crypto.Hash(0))
	case *ecdsa.PublicKey:
		switch k.Curve.Params().BitSize {
		case 256:
			d := sha256.Sum256(msg)
			digest, opts = d[:], crypto.SHA256
		case 384:
			d := sha512.Sum384(msg)
			digest, opts = d[:], crypto.SHA384
		case 521:
			d := sha512.Sum512(msg)
			digest, opts = d[:], crypto.SHA512
		default:
			return nil, errors.New("unsupported curve")
		}
		return key.Sign(rand.Reader, digest, opts)
	}
	return nil, fmt.Errorf("unsupported key type %T", key.Public())
}

// NewKey makes an Ed25519 key pair as PEM.
func NewKey() (private, public []byte, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, nil, err
	}
	pubDER, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER}),
		pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}), nil
}

// ParsePrivateKey reads a PKCS #8 PEM key, ECDSA or Ed25519.
func ParsePrivateKey(b []byte) (crypto.Signer, error) {
	block, _ := pem.Decode(b)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, errors.New("want an unencrypted PKCS #8 \"PRIVATE KEY\" PEM file")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	switch k := k.(type) {
	case ed25519.PrivateKey:
		return k, nil
	case *ecdsa.PrivateKey:
		return k, nil
	}
	return nil, fmt.Errorf("unsupported key type %T", k)
}
