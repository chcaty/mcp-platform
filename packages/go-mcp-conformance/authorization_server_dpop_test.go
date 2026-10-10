package mcpconformance

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"strings"
	"testing"
)

func TestAuthorizationServerDPoPProofAlgorithms(t *testing.T) {
	for _, alg := range asSupportedAlgs {
		t.Run(alg, func(t *testing.T) {
			key, err := makeASDPoPKey(alg)
			if err != nil {
				t.Fatal(err)
			}
			proof, err := key.proof("https://example.test/token?issuer=tenant", "server-nonce")
			if err != nil {
				t.Fatal(err)
			}
			parts := strings.Split(proof, ".")
			if len(parts) != 3 {
				t.Fatalf("JWT segments = %d", len(parts))
			}
			var header, claims map[string]any
			for index, dest := range []*map[string]any{&header, &claims} {
				data, err := base64.RawURLEncoding.DecodeString(parts[index])
				if err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(data, dest); err != nil {
					t.Fatal(err)
				}
			}
			if header["alg"] != alg || claims["htu"] != "https://example.test/token" || claims["nonce"] != "server-nonce" || claims["htm"] != "POST" {
				t.Fatalf("invalid proof: header=%v claims=%v", header, claims)
			}
			signature, err := base64.RawURLEncoding.DecodeString(parts[2])
			if err != nil {
				t.Fatal(err)
			}
			input := []byte(parts[0] + "." + parts[1])
			var hash crypto.Hash
			switch {
			case strings.HasSuffix(alg, "256"):
				hash = crypto.SHA256
			case strings.HasSuffix(alg, "384"):
				hash = crypto.SHA384
			case strings.HasSuffix(alg, "512"):
				hash = crypto.SHA512
			}
			var digest []byte
			if hash != 0 {
				h := hash.New()
				_, _ = h.Write(input)
				digest = h.Sum(nil)
			}
			switch private := key.private.(type) {
			case *ecdsa.PrivateKey:
				width := len(signature) / 2
				if !ecdsa.Verify(&private.PublicKey, digest, new(big.Int).SetBytes(signature[:width]), new(big.Int).SetBytes(signature[width:])) {
					t.Fatal("ECDSA signature invalid")
				}
			case *rsa.PrivateKey:
				if strings.HasPrefix(alg, "PS") {
					err = rsa.VerifyPSS(&private.PublicKey, hash, digest, signature, nil)
				} else {
					err = rsa.VerifyPKCS1v15(&private.PublicKey, hash, digest, signature)
				}
				if err != nil {
					t.Fatal(err)
				}
			case ed25519.PrivateKey:
				if !ed25519.Verify(private.Public().(ed25519.PublicKey), input, signature) {
					t.Fatal("EdDSA signature invalid")
				}
			}
		})
	}
}
