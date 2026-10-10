package mcpconformance

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"testing"
	"time"
)

func TestValidateDPoPProofBinding(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	x := base64.RawURLEncoding.EncodeToString(key.X.FillBytes(make([]byte, 32)))
	y := base64.RawURLEncoding.EncodeToString(key.Y.FillBytes(make([]byte, 32)))
	jwk := map[string]any{"kty": "EC", "crv": "P-256", "x": x, "y": y}
	first, err := signEnterpriseJWT(key, map[string]any{"alg": "ES256", "typ": "dpop+jwt", "jwk": jwk}, map[string]any{"htm": "POST", "htu": "https://resource.example/mcp", "iat": time.Now().Unix(), "jti": "one"})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := validateDPoPProof(first, "POST", "https://resource.example/mcp", "")
	if err != nil {
		t.Fatal(err)
	}
	token := mintDPoPBoundToken(parsed.Thumbprint)
	athDigest := sha256.Sum256([]byte(token))
	bound, err := signEnterpriseJWT(key, map[string]any{"alg": "ES256", "typ": "dpop+jwt", "jwk": jwk}, map[string]any{"htm": "POST", "htu": "https://resource.example/mcp", "iat": time.Now().Unix(), "jti": "two", "ath": base64.RawURLEncoding.EncodeToString(athDigest[:])})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := validateDPoPProof(bound, "POST", "https://resource.example/mcp", token); err != nil {
		t.Fatal(err)
	}
	if _, err := validateDPoPProof(bound, "GET", "https://resource.example/mcp", token); err == nil {
		t.Fatal("wrong method accepted")
	}
	if _, err := validateDPoPProof(bound, "POST", "https://resource.example/other", token); err == nil {
		t.Fatal("wrong URI accepted")
	}
	if _, err := validateDPoPProof(bound, "POST", "https://resource.example/mcp", token+"changed"); err == nil {
		t.Fatal("wrong token accepted")
	}
}
