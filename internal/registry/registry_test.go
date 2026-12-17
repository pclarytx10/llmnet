package registry

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pclarytx10/llmnet/internal/oms"
)

var (
	a = strings.Repeat("a", 64)
	b = strings.Repeat("b", 64)
)

func list(version int, ids ...string) *List {
	now := time.Now().UTC().Truncate(time.Second)
	l := &List{Version: version, Issued: now, Expires: now.Add(time.Hour)}
	for _, id := range ids {
		l.Models = append(l.Models, Model{ModelID: id, Name: "org/model", ApprovedOn: now})
	}
	return l
}

func keys(t *testing.T) (key []byte, pub []byte) {
	t.Helper()
	key, pub, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return key, pub
}

func signed(t *testing.T, l *List, private []byte) []byte {
	t.Helper()
	k, err := ParsePrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Sign(l, k)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSignVerify(t *testing.T) {
	private, public := keys(t)
	bundle := signed(t, list(1, a), private)
	l, err := Verify(bundle, public)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := l.Approved(a, now); err != nil {
		t.Error(err)
	}
	if l.Approved(b, now) == nil || l.Approved(a, l.Expires) == nil {
		t.Error("approved a model that isn't listed, or from an expired list")
	}
	end := now.Add(-time.Minute)
	l.Models[0].Until = &end
	if l.Approved(a, now) == nil {
		t.Error("approved past its end date")
	}

	_, other := keys(t)
	if _, err := Verify(bundle, other); err == nil {
		t.Error("accepted another key's list")
	}
	var bb oms.Bundle
	if err := json.Unmarshal(bundle, &bb); err != nil {
		t.Fatal(err)
	}
	payload, err := base64.StdEncoding.DecodeString(bb.DSSEEnvelope.Payload)
	if err != nil {
		t.Fatal(err)
	}
	bb.DSSEEnvelope.Payload = base64.StdEncoding.EncodeToString([]byte(strings.ReplaceAll(string(payload), a, b)))
	tampered, _ := json.Marshal(bb)
	if _, err := Verify(tampered, public); err == nil {
		t.Error("accepted a changed list")
	}
	// Not a model signature, and vice versa.
	pub, _ := oms.ParsePublicKey(public)
	if _, err := oms.VerifyWithKey(bundle, pub); err == nil {
		t.Error("a registry list passed as a model signature")
	}
}

func TestECDSA(t *testing.T) {
	for _, curve := range []elliptic.Curve{elliptic.P256(), elliptic.P384(), elliptic.P521()} {
		k, err := ecdsa.GenerateKey(curve, rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		bundle, err := Sign(list(1, a), k)
		if err != nil {
			t.Fatal(err)
		}
		der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Verify(bundle, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})); err != nil {
			t.Error(curve.Params().Name, err)
		}
	}
}

func TestStrict(t *testing.T) {
	for _, bad := range []string{
		`{"models":[],"extra":1}`,
		`{"models":[{"model_id":"` + strings.Repeat("A", 64) + `"}]}`,
		`{"models":[{"model_id":"` + a + `"},{"model_id":"` + a + `"}]}`,
		`{"models":[{"model_id":"` + a + `","note":"\u001b[2J"}]}`,
		`{"models":[]} {}`,
	} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	private, _ := keys(t)
	k, _ := ParsePrivateKey(private)
	if _, err := Sign(list(0, a), k); err == nil {
		t.Error("signed without a version")
	}
}

func TestUseAndLoad(t *testing.T) {
	dir := t.TempDir()
	private, public := keys(t)
	if Load(dir) != nil {
		t.Fatal("a registry where none is set")
	}
	v2 := signed(t, list(2, a), private)
	if _, err := Use(dir, v2, nil); err == nil {
		t.Error("used a list with no key")
	}
	if _, err := Use(dir, v2, public); err != nil {
		t.Fatal(err)
	}
	if r := Load(dir); r == nil || r.Err != nil || r.List.Version != 2 {
		t.Fatalf("loaded %+v", r)
	}
	// Going back would undo a removal.
	if _, err := Use(dir, signed(t, list(1, a, b), private), nil); !errors.Is(err, ErrOlder) {
		t.Error("older list:", err)
	}
	if _, err := Use(dir, signed(t, list(2, b), private), nil); !errors.Is(err, ErrOlder) {
		t.Error("different list of the same version:", err)
	}
	if _, err := Use(dir, v2, nil); err != nil {
		t.Error("the same list again:", err)
	}
	if _, err := Use(dir, signed(t, list(3, b), private), nil); err != nil {
		t.Fatal(err)
	}

	// Anything wrong with the list leaves a registry that approves nothing.
	p := filepath.Join(dir, ListFile)
	if err := os.WriteFile(p, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := Load(dir); r == nil || r.Err == nil {
		t.Error("damaged list:", r)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if r := Load(dir); r == nil || r.Err == nil {
		t.Error("missing list:", r)
	}
	if err := Off(dir); err != nil || Load(dir) != nil {
		t.Error("off:", err)
	}
}
