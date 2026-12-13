package oms

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pclarytx10/llmnet/internal/modelid"
)

// makeBundle builds a key-signed bundle in the shape model_signing emits.
func makeBundle(t *testing.T, sign func([]byte) []byte, files []modelid.File) []byte {
	t.Helper()
	var res []Resource
	for _, f := range files {
		res = append(res, Resource{Name: f.Path, Algorithm: "sha256", Digest: f.SHA256})
	}
	st := Statement{
		Type:          StatementType,
		Subject:       []Subject{{Name: "model", Digest: map[string]string{"sha256": subjectDigest(files)}}},
		PredicateType: PredicateType,
		Predicate:     Predicate{Serialization: json.RawMessage(`{"method":"files","hash_type":"sha256"}`), Resources: res},
	}
	payload, _ := json.Marshal(st)
	sig := sign(PAE(PayloadType, payload))
	b := Bundle{
		MediaType:            "application/vnd.dev.sigstore.bundle.v0.3+json",
		VerificationMaterial: json.RawMessage(`{"publicKey":{"hint":"test"}}`),
		DSSEEnvelope: &Envelope{
			Payload:     base64.StdEncoding.EncodeToString(payload),
			PayloadType: PayloadType,
			Signatures:  []Signature{{Sig: base64.StdEncoding.EncodeToString(sig)}},
		},
	}
	out, _ := json.Marshal(b)
	return out
}

func subjectDigest(files []modelid.File) string {
	h := sha256.New()
	for _, f := range files {
		raw, _ := hex.DecodeString(f.SHA256)
		h.Write(raw)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func pemOf(t *testing.T, pub any) []byte {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

func modelDir(t *testing.T) (string, []modelid.File) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "model.safetensors"), []byte("weights"), 0o644)
	os.WriteFile(filepath.Join(root, "config.json"), []byte("{}"), 0o644)
	files, err := modelid.HashDir(root, modelid.DefaultIgnore)
	if err != nil {
		t.Fatal(err)
	}
	return root, files
}

func TestECDSARoundTripAndTamper(t *testing.T) {
	root, files := modelDir(t)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	bundle := makeBundle(t, func(m []byte) []byte {
		d := sha256.Sum256(m)
		s, _ := ecdsa.SignASN1(rand.Reader, key, d[:])
		return s
	}, files)
	pub, err := ParsePublicKey(pemOf(t, &key.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	st, err := VerifyWithKey(bundle, pub)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := st.Files()
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckFiles(signed, files); err != nil {
		t.Fatal(err)
	}

	// Tampered file on disk.
	os.WriteFile(filepath.Join(root, "model.safetensors"), []byte("backdoor"), 0o644)
	onDisk, _ := modelid.HashDir(root, modelid.DefaultIgnore)
	if err := CheckFiles(signed, onDisk); err == nil || !strings.Contains(err.Error(), "digest mismatch") {
		t.Fatalf("tamper not caught: %v", err)
	}
	// Extra file on disk.
	os.WriteFile(filepath.Join(root, "evil.py"), []byte("x"), 0o644)
	onDisk, _ = modelid.HashDir(root, modelid.DefaultIgnore)
	if err := CheckFiles(signed, onDisk); err == nil || !strings.Contains(err.Error(), "unsigned file") {
		t.Fatalf("extra file not caught: %v", err)
	}
}

func TestWrongKeyAndTamperedPayload(t *testing.T) {
	_, files := modelDir(t)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	bundle := makeBundle(t, func(m []byte) []byte {
		d := sha256.Sum256(m)
		s, _ := ecdsa.SignASN1(rand.Reader, key, d[:])
		return s
	}, files)
	if _, err := VerifyWithKey(bundle, &other.PublicKey); err == nil {
		t.Fatal("verified with the wrong key")
	}
	// Swap a digest inside the signed payload.
	var b Bundle
	json.Unmarshal(bundle, &b)
	p, _ := base64.StdEncoding.DecodeString(b.DSSEEnvelope.Payload)
	p = []byte(strings.Replace(string(p), files[0].SHA256, strings.Repeat("a", 64), 1))
	b.DSSEEnvelope.Payload = base64.StdEncoding.EncodeToString(p)
	tampered, _ := json.Marshal(b)
	if _, err := VerifyWithKey(tampered, &key.PublicKey); err == nil {
		t.Fatal("verified a tampered payload")
	}
}

func TestEd25519(t *testing.T) {
	_, files := modelDir(t)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	bundle := makeBundle(t, func(m []byte) []byte { return ed25519.Sign(priv, m) }, files)
	if _, err := VerifyWithKey(bundle, pub); err != nil {
		t.Fatal(err)
	}
}

// TestReferenceFixture checks a bundle produced by the model_signing
// reference tool, if testdata/reference exists (see testdata/README.md).
func TestReferenceFixture(t *testing.T) {
	dir := filepath.Join("..", "..", "testdata", "reference")
	bundle, err := os.ReadFile(filepath.Join(dir, "model.sig"))
	if err != nil {
		t.Skip("no reference fixture; see testdata/README.md")
	}
	pemBytes, err := os.ReadFile(filepath.Join(dir, "key.pub"))
	if err != nil {
		t.Fatal(err)
	}
	pub, err := ParsePublicKey(pemBytes)
	if err != nil {
		t.Fatal(err)
	}
	st, err := VerifyWithKey(bundle, pub)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := st.Files()
	if err != nil {
		t.Fatal(err)
	}
	onDisk, err := modelid.HashDir(filepath.Join(dir, "model"), modelid.DefaultIgnore)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckFiles(signed, onDisk); err != nil {
		t.Fatal(err)
	}

	// A changed file in a copy of the reference model must fail.
	cp := t.TempDir()
	for _, f := range onDisk {
		b, _ := os.ReadFile(filepath.Join(dir, "model", filepath.FromSlash(f.Path)))
		os.MkdirAll(filepath.Dir(filepath.Join(cp, filepath.FromSlash(f.Path))), 0o755)
		os.WriteFile(filepath.Join(cp, filepath.FromSlash(f.Path)), b, 0o644)
	}
	os.WriteFile(filepath.Join(cp, "model.safetensors"), []byte("tampered\n"), 0o644)
	tampered, _ := modelid.HashDir(cp, modelid.DefaultIgnore)
	if err := CheckFiles(signed, tampered); err == nil {
		t.Fatal("tampered copy of the reference model passed")
	}

	// A subject digest that disagrees with the resources must fail.
	st.Subject[0].Digest["sha256"] = strings.Repeat("0", 64)
	if _, err := st.Files(); err == nil {
		t.Fatal("bad subject digest accepted")
	}
}
