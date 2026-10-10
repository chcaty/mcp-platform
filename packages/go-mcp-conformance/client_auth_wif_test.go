package mcpconformance

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"testing"
	"time"
)

func TestWorkloadJWTValidation(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	valid, err := signWorkloadJWT(key, "https://issuer.example", time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if id, err := verifyWorkloadJWT(valid, "https://issuer.example", &key.PublicKey); err != nil || id != "wif-assertion-verified" {
		t.Fatalf("valid: %s, %v", id, err)
	}
	if id, err := verifyWorkloadJWT(valid, "https://other.example", &key.PublicKey); err == nil || id != "wif-assertion-audience" {
		t.Fatalf("audience: %s, %v", id, err)
	}
	expired, err := signWorkloadJWT(key, "https://issuer.example", time.Now().Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if id, err := verifyWorkloadJWT(expired, "https://issuer.example", &key.PublicKey); err == nil || id != "wif-assertion-expired" {
		t.Fatalf("expired: %s, %v", id, err)
	}
}
