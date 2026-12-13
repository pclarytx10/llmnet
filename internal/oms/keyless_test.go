package oms

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/sigstore/sigstore-go/pkg/testing/ca"

	"github.com/pclarytx10/llmnet/internal/modelid"
)

const (
	testIssuer  = "https://token.actions.githubusercontent.com"
	testSubject = "https://github.com/acme/models/.github/workflows/sign.yml@refs/heads/main"
)

// In-memory Sigstore: its own Fulcio CA, Rekor log and timestamp
// authority. Its leaf certificates carry no SCTs, so the tests use a
// policy without the SCT requirement, and one test checks that the
// production policy refuses them.
var testPolicy = keylessPolicy{requireSCT: false}

func statementPayload(t *testing.T, files []modelid.File, predicateType string) []byte {
	t.Helper()
	var res []Resource
	for _, f := range files {
		res = append(res, Resource{Name: f.Path, Algorithm: "sha256", Digest: f.SHA256})
	}
	st := Statement{
		Type:          StatementType,
		Subject:       []Subject{{Name: "model", Digest: map[string]string{"sha256": subjectDigest(files)}}},
		PredicateType: predicateType,
		Predicate:     Predicate{Serialization: json.RawMessage(`{"method":"files","hash_type":"sha256"}`), Resources: res},
	}
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func virtualSigstore(t *testing.T) *ca.VirtualSigstore {
	t.Helper()
	vs, err := ca.NewVirtualSigstore()
	if err != nil {
		t.Fatal(err)
	}
	return vs
}

func TestKeylessRoundTrip(t *testing.T) {
	vs := virtualSigstore(t)
	_, files := modelDir(t)
	entity, err := vs.Attest(testSubject, testIssuer, statementPayload(t, files, PredicateType))
	if err != nil {
		t.Fatal(err)
	}
	st, signer, err := verifyKeyless(entity, vs, []Identity{{Issuer: testIssuer, Subject: testSubject}}, testPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if signer.Subject != testSubject || signer.Issuer != testIssuer || signer.SignedAt.IsZero() {
		t.Fatalf("signer %+v", signer)
	}
	signed, err := st.Files()
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckFiles(signed, files); err != nil {
		t.Fatal(err)
	}
	// A changed file on disk is caught by the file check that follows.
	changed := append([]modelid.File(nil), files...)
	changed[0].SHA256 = strings.Repeat("a", 64)
	if err := CheckFiles(signed, changed); err == nil {
		t.Fatal("changed file not caught")
	}
}

func TestKeylessIdentityPolicy(t *testing.T) {
	vs := virtualSigstore(t)
	_, files := modelDir(t)
	entity, err := vs.Attest(testSubject, testIssuer, statementPayload(t, files, PredicateType))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		ids  []Identity
		ok   bool
	}{
		{"no identity", nil, false},
		{"wrong subject", []Identity{{Issuer: testIssuer, Subject: "https://github.com/evil/models/.github/workflows/sign.yml@refs/heads/main"}}, false},
		{"wrong issuer", []Identity{{Issuer: "https://accounts.google.com", Subject: testSubject}}, false},
		{"subject regex", []Identity{{Issuer: testIssuer, SubjectRegex: `https://github\.com/acme/.*`}}, true},
		{"regex is anchored", []Identity{{Issuer: testIssuer, SubjectRegex: `github\.com/acme/models`}}, false},
		{"any of several", []Identity{{Issuer: testIssuer, Subject: "someone-else"}, {Issuer: testIssuer, Subject: testSubject}}, true},
	}
	for _, c := range cases {
		_, _, err := verifyKeyless(entity, vs, c.ids, testPolicy)
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
}

// A regex that only appears inside a longer value must not match.
func TestKeylessRegexCannotMatchInsideOtherURL(t *testing.T) {
	vs := virtualSigstore(t)
	_, files := modelDir(t)
	evil := "https://evil.example/?u=https://github.com/acme/models"
	entity, err := vs.Attest(evil, testIssuer, statementPayload(t, files, PredicateType))
	if err != nil {
		t.Fatal(err)
	}
	ids := []Identity{{Issuer: testIssuer, SubjectRegex: `https://github\.com/acme/.*`}}
	if _, _, err := verifyKeyless(entity, vs, ids, testPolicy); err == nil {
		t.Fatal("unanchored match accepted")
	}
}

func TestKeylessUntrustedSigstore(t *testing.T) {
	signer, other := virtualSigstore(t), virtualSigstore(t)
	_, files := modelDir(t)
	entity, err := signer.Attest(testSubject, testIssuer, statementPayload(t, files, PredicateType))
	if err != nil {
		t.Fatal(err)
	}
	ids := []Identity{{Issuer: testIssuer, Subject: testSubject}}
	if _, _, err := verifyKeyless(entity, other, ids, testPolicy); err == nil {
		t.Fatal("signature from an untrusted CA and log accepted")
	}
}

func TestKeylessProductionPolicyRequiresSCT(t *testing.T) {
	vs := virtualSigstore(t)
	_, files := modelDir(t)
	entity, err := vs.Attest(testSubject, testIssuer, statementPayload(t, files, PredicateType))
	if err != nil {
		t.Fatal(err)
	}
	ids := []Identity{{Issuer: testIssuer, Subject: testSubject}}
	if _, _, err := verifyKeyless(entity, vs, ids, productionPolicy); err == nil {
		t.Fatal("certificate without an SCT accepted")
	}
}

func TestKeylessRejectsOtherStatements(t *testing.T) {
	vs := virtualSigstore(t)
	_, files := modelDir(t)
	entity, err := vs.Attest(testSubject, testIssuer, statementPayload(t, files, "https://slsa.dev/provenance/v1"))
	if err != nil {
		t.Fatal(err)
	}
	ids := []Identity{{Issuer: testIssuer, Subject: testSubject}}
	if _, _, err := verifyKeyless(entity, vs, ids, testPolicy); err == nil || !strings.Contains(err.Error(), "predicate type") {
		t.Fatalf("SLSA statement accepted as a model signature: %v", err)
	}
}

func TestKeylessRefusesKeyBundle(t *testing.T) {
	vs := virtualSigstore(t)
	_, files := modelDir(t)
	b := makeBundle(t, func([]byte) []byte { return []byte("sig") }, files)
	_, _, err := VerifyKeyless(b, vs, []Identity{{Issuer: testIssuer, Subject: testSubject}})
	if err == nil {
		t.Fatal("key-signed bundle accepted as keyless")
	}
}

// A real keyless bundle from model-signing 1.1.0's test vectors, signed
// through Sigstore's public-good Fulcio and Rekor, checked offline against
// a snapshot of the public-good trusted root with the production policy
// (SCT, transparency log entry and trusted time all required).
func TestPublicGoodFixture(t *testing.T) {
	const dir = "../../testdata/sigstore-public-good"
	bundleJSON, err := os.ReadFile(dir + "/model.sig")
	if err != nil {
		t.Fatal(err)
	}
	tm, err := TrustedRootFromFile(dir + "/trusted_root.json")
	if err != nil {
		t.Fatal(err)
	}
	ids := []Identity{{Subject: "stefanb@us.ibm.com", Issuer: "https://sigstore.verify.ibm.com/oauth2"}}
	st, signer, err := VerifyKeyless(bundleJSON, tm, ids)
	if err != nil {
		t.Fatal(err)
	}
	if signer.Subject != "stefanb@us.ibm.com" || signer.SignedAt.Year() != 2025 {
		t.Fatalf("signer %+v", signer)
	}
	signed, err := st.Files()
	if err != nil {
		t.Fatal(err)
	}
	ignore := append(append([]string(nil), modelid.DefaultIgnore...), "ignore-me")
	onDisk, err := modelid.HashDir(dir+"/model", ignore)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckFiles(signed, onDisk); err != nil {
		t.Fatal(err)
	}

	// Someone else's identity, or another issuer, is refused.
	for _, bad := range []Identity{
		{Subject: "someone@example.com", Issuer: "https://sigstore.verify.ibm.com/oauth2"},
		{Subject: "stefanb@us.ibm.com", Issuer: "https://accounts.google.com"},
	} {
		if _, _, err := VerifyKeyless(bundleJSON, tm, []Identity{bad}); err == nil {
			t.Errorf("accepted with identity %s", bad)
		}
	}

	// The same signature can't be passed off as a key-signed bundle.
	if _, err := VerifyWithKey(bundleJSON, nil); err == nil {
		t.Error("verified with no key")
	}
}
