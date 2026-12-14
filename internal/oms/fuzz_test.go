package oms

import (
	"crypto/ed25519"
	"testing"
)

func FuzzBundle(f *testing.F) {
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		f.Fatal(err)
	}
	f.Add([]byte(`{"dsseEnvelope":{"payload":"e30=","payloadType":"application/vnd.in-toto+json","signatures":[{"sig":"AA=="}]}}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		if st, err := VerifyWithKey(b, pub); err == nil {
			st.Files()
		}
	})
}
