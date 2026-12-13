package oms

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/tuf"
	"github.com/sigstore/sigstore-go/pkg/verify"
)

// Identity is a publisher identity to accept for keyless signatures: the
// OIDC issuer and the certificate subject (an email address, or a CI
// workflow URI). Each may be given exactly or as a regular expression.
// Regular expressions are matched in full.
type Identity struct {
	Issuer       string `json:"issuer,omitempty"`
	IssuerRegex  string `json:"issuer_regex,omitempty"`
	Subject      string `json:"subject,omitempty"`
	SubjectRegex string `json:"subject_regex,omitempty"`
}

func (i Identity) String() string {
	subj, iss := i.Subject, i.Issuer
	if subj == "" {
		subj = "/" + i.SubjectRegex + "/"
	}
	if iss == "" {
		iss = "/" + i.IssuerRegex + "/"
	}
	return subj + " via " + iss
}

// KeylessSigner describes who signed, from the verified certificate.
type KeylessSigner struct {
	Subject  string    `json:"subject"`
	Issuer   string    `json:"issuer"`
	SignedAt time.Time `json:"signed_at"` // from the transparency log or a timestamp authority
}

func (s KeylessSigner) String() string { return "sigstore " + s.Subject + " via " + s.Issuer }

// keylessPolicy sets which proofs are required. Production requires a
// certificate transparency proof (SCT), a Rekor entry, and a trusted time.
type keylessPolicy struct{ requireSCT bool }

var productionPolicy = keylessPolicy{requireSCT: true}

// PublicGoodTrustedRoot fetches Sigstore's public-good trusted root
// (Fulcio CAs, Rekor and CT log keys, timestamp authorities) over TUF,
// starting from the root embedded in sigstore-go. The TUF client caches
// it under ~/.sigstore.
func PublicGoodTrustedRoot() (root.TrustedMaterial, error) {
	tr, err := root.FetchTrustedRootWithOptions(tuf.DefaultOptions())
	if err != nil {
		return nil, fmt.Errorf("fetch sigstore trusted root: %w", err)
	}
	return tr, nil
}

// TrustedRootFromFile loads a trusted_root.json, for offline use.
func TrustedRootFromFile(path string) (root.TrustedMaterial, error) {
	return root.NewTrustedRootFromPath(path)
}

// VerifyKeyless verifies an OMS bundle signed with a short-lived Fulcio
// certificate. It checks the certificate chain, the certificate
// transparency proof, the Rekor log entry and a trusted signing time, and
// that the certificate identity matches one of ids. It returns the signed
// statement; the caller must still compare its files with the disk.
func VerifyKeyless(bundleJSON []byte, tm root.TrustedMaterial, ids []Identity) (*Statement, *KeylessSigner, error) {
	b := &bundle.Bundle{}
	if err := b.UnmarshalJSON(bundleJSON); err != nil {
		return nil, nil, fmt.Errorf("parse bundle: %w", err)
	}
	return verifyKeyless(b, tm, ids, productionPolicy)
}

func verifyKeyless(entity verify.SignedEntity, tm root.TrustedMaterial, ids []Identity, pol keylessPolicy) (*Statement, *KeylessSigner, error) {
	if len(ids) == 0 {
		return nil, nil, errors.New("no publisher identity given: a keyless signature proves only who signed, so say whom to accept")
	}
	vc, err := entity.VerificationContent()
	if err != nil {
		return nil, nil, err
	}
	if vc.Certificate() == nil {
		return nil, nil, errors.New("bundle is signed with a key, not a certificate; verify it with --key")
	}

	// Read the statement to learn its subject digest. It is not trusted
	// until sigstore-go has verified the envelope signature below.
	sc, err := entity.SignatureContent()
	if err != nil {
		return nil, nil, err
	}
	ec := sc.EnvelopeContent()
	if ec == nil {
		return nil, nil, errors.New("bundle has no DSSE envelope")
	}
	env := ec.RawEnvelope()
	if env.PayloadType != PayloadType {
		return nil, nil, fmt.Errorf("unexpected payload type %q", env.PayloadType)
	}
	if len(env.Signatures) != 1 {
		return nil, nil, fmt.Errorf("expected exactly one signature, got %d", len(env.Signatures))
	}
	payload, err := base64.StdEncoding.DecodeString(env.Payload)
	if err != nil {
		return nil, nil, fmt.Errorf("decode payload: %w", err)
	}
	st, err := parseStatement(payload)
	if err != nil {
		return nil, nil, err
	}
	if len(st.Subject) != 1 {
		return nil, nil, fmt.Errorf("expected one subject, got %d", len(st.Subject))
	}
	digest, err := hex.DecodeString(st.Subject[0].Digest["sha256"])
	if err != nil || len(digest) != 32 {
		return nil, nil, errors.New("subject has no valid sha256 digest")
	}

	opts := []verify.VerifierOption{
		verify.WithTransparencyLog(1),
		verify.WithObserverTimestamps(1),
	}
	if pol.requireSCT {
		opts = append(opts, verify.WithSignedCertificateTimestamps(1))
	}
	v, err := verify.NewVerifier(tm, opts...)
	if err != nil {
		return nil, nil, err
	}
	var policyOpts []verify.PolicyOption
	for _, id := range ids {
		ci, err := verify.NewShortCertificateIdentity(id.Issuer, anchor(id.IssuerRegex), id.Subject, anchor(id.SubjectRegex))
		if err != nil {
			return nil, nil, fmt.Errorf("identity %s: %w", id, err)
		}
		policyOpts = append(policyOpts, verify.WithCertificateIdentity(ci))
	}
	res, err := v.Verify(entity, verify.NewPolicy(verify.WithArtifactDigest("sha256", digest), policyOpts...))
	if err != nil {
		return nil, nil, fmt.Errorf("keyless verification failed: %w", err)
	}

	signer := &KeylessSigner{}
	if res.Signature != nil && res.Signature.Certificate != nil {
		signer.Subject = res.Signature.Certificate.SubjectAlternativeName
		signer.Issuer = res.Signature.Certificate.Issuer
	}
	for _, ts := range res.VerifiedTimestamps {
		if signer.SignedAt.IsZero() || ts.Timestamp.Before(signer.SignedAt) {
			signer.SignedAt = ts.Timestamp.UTC()
		}
	}
	return st, signer, nil
}

// anchor makes a regular expression match the whole value, so that
// "https://github.com/acme/.*" can't match "https://evil.example/?https://github.com/acme/x".
func anchor(re string) string {
	if re == "" {
		return ""
	}
	if !strings.HasPrefix(re, "^") {
		re = "^(?:" + re + ")"
	}
	if !strings.HasSuffix(re, "$") {
		re += "$"
	}
	return re
}
