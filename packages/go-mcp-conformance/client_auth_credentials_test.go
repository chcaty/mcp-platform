package mcpconformance

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"testing"
)

func TestVerifyClientAssertionES256(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	encode := func(value map[string]any) string {
		data, _ := json.Marshal(value)
		return base64.RawURLEncoding.EncodeToString(data)
	}
	header := encode(map[string]any{"alg": "ES256", "typ": "JWT"})
	claims := encode(map[string]any{"iss": "conformance-test-client", "sub": "conformance-test-client", "aud": "https://issuer.example"})
	input := header + "." + claims
	digest := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	assertion := input + "." + base64.RawURLEncoding.EncodeToString(sig)
	if err := verifyClientAssertion(assertion, "https://issuer.example", &key.PublicKey); err != nil {
		t.Fatal(err)
	}
	if err := verifyClientAssertion(assertion, "https://other.example", &key.PublicKey); err == nil {
		t.Fatal("wrong audience accepted")
	}
	if err := verifyClientAssertion(assertion+"tamper", "https://issuer.example", &key.PublicKey); err == nil {
		t.Fatal("tampered signature accepted")
	}
}
