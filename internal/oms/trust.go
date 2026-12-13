package oms

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/sigstore/sigstore-go/pkg/root"
)

// Trust says which publisher signatures to accept: a public key, or one or
// more keyless identities. Exactly one of the two must be set.
type Trust struct {
	KeyPEM     []byte
	Identities []Identity
	// TrustedRoot is used for keyless checks. When nil, Sigstore's
	// public-good root is fetched over TUF.
	TrustedRoot root.TrustedMaterial
}

// VerifyBundle verifies an OMS bundle under t and returns the signed
// statement and a description of the signer. The caller must still
// compare the statement's files with the disk.
func VerifyBundle(bundleJSON []byte, t Trust) (*Statement, string, error) {
	switch {
	case len(t.KeyPEM) > 0 && len(t.Identities) > 0:
		return nil, "", errors.New("give a key or a keyless identity, not both")
	case len(t.KeyPEM) > 0:
		pub, err := ParsePublicKey(t.KeyPEM)
		if err != nil {
			return nil, "", err
		}
		st, err := VerifyWithKey(bundleJSON, pub)
		if err != nil {
			return nil, "", err
		}
		return st, "key sha256:" + KeyFingerprint(t.KeyPEM), nil
	case len(t.Identities) > 0:
		tm := t.TrustedRoot
		if tm == nil {
			var err error
			if tm, err = PublicGoodTrustedRoot(); err != nil {
				return nil, "", err
			}
		}
		st, signer, err := VerifyKeyless(bundleJSON, tm, t.Identities)
		if err != nil {
			return nil, "", err
		}
		return st, signer.String(), nil
	}
	return nil, "", errors.New("no publisher key or keyless identity given")
}

// KeyFingerprint is a short, stable label for a PEM public key.
func KeyFingerprint(pemBytes []byte) string {
	sum := sha256.Sum256(pemBytes)
	return hex.EncodeToString(sum[:8])
}
