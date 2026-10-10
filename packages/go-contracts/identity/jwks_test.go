package identity

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	testIssuer   = "https://keycloak.example.com/realms/company"
	testAudience = "mcp-platform"
)

// jwksServer serves a JWKS document and counts every fetch, so a test can prove
// the client cached the document or refetched it exactly once.
type jwksServer struct {
	*httptest.Server

	fetches atomic.Int64
	mu      sync.Mutex
	keys    []JWK
}

func newJWKSServer(t *testing.T, keys ...JWK) *jwksServer {
	t.Helper()
	server := &jwksServer{keys: keys}
	server.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		server.fetches.Add(1)
		server.mu.Lock()
		current := append([]JWK(nil), server.keys...)
		server.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": current})
	}))
	t.Cleanup(server.Close)
	return server
}

// rotate replaces the served key set, standing in for a Keycloak key rotation.
func (s *jwksServer) rotate(keys ...JWK) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = keys
}

func (s *jwksServer) fetchCount() int64 { return s.fetches.Load() }

func generateTestRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	return key
}

func rsaJWK(kid, alg string, key *rsa.PublicKey) JWK {
	return JWK{
		Kty: "RSA",
		Kid: kid,
		Use: "sig",
		Alg: alg,
		N:   base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
		E:   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
	}
}

func ecJWK(kid string, key *ecdsa.PublicKey) JWK {
	size := (key.Curve.Params().BitSize + 7) / 8
	return JWK{
		Kty: "EC",
		Kid: kid,
		Use: "sig",
		Alg: "ES256",
		Crv: "P-256",
		X:   base64.RawURLEncoding.EncodeToString(key.X.FillBytes(make([]byte, size))),
		Y:   base64.RawURLEncoding.EncodeToString(key.Y.FillBytes(make([]byte, size))),
	}
}

// jwsSigningInput builds the base64url header.payload prefix a JWS signs.
func jwsSigningInput(t *testing.T, header, claims map[string]any) string {
	t.Helper()
	headerJSON, err := json.Marshal(header)
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(headerJSON) + "." +
		base64.RawURLEncoding.EncodeToString(claimsJSON)
}

// signRS256 builds a compact JWS by hand: no JWT library is involved.
func signRS256(t *testing.T, key *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	header := map[string]any{"alg": "RS256", "typ": "JWT"}
	if kid != "" {
		header["kid"] = kid
	}
	input := jwsSigningInput(t, header, claims)
	digest := sha256.Sum256([]byte(input))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign RS256: %v", err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(signature)
}

// signPS256 builds a compact PS256 JWS with the RFC 7518 salt length (digest
// size), so the verifier's PSS options have to match exactly.
func signPS256(t *testing.T, key *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	header := map[string]any{"alg": "PS256", "typ": "JWT"}
	if kid != "" {
		header["kid"] = kid
	}
	input := jwsSigningInput(t, header, claims)
	digest := sha256.Sum256([]byte(input))
	options := &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: crypto.SHA256}
	signature, err := rsa.SignPSS(rand.Reader, key, crypto.SHA256, digest[:], options)
	if err != nil {
		t.Fatalf("sign PS256: %v", err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(signature)
}

// signES256 builds a compact ES256 JWS with the raw r||s signature encoding.
func signES256(t *testing.T, key *ecdsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	header := map[string]any{"alg": "ES256", "typ": "JWT"}
	if kid != "" {
		header["kid"] = kid
	}
	input := jwsSigningInput(t, header, claims)
	digest := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatalf("sign ES256: %v", err)
	}
	size := (key.Curve.Params().BitSize + 7) / 8
	signature := append(r.FillBytes(make([]byte, size)), s.FillBytes(make([]byte, size))...)
	return input + "." + base64.RawURLEncoding.EncodeToString(signature)
}

// signWithAlgorithm builds a JWS whose header names an algorithm the verifier
// must reject. The signature is a real RS256 one so only the algorithm decides.
func signWithAlgorithm(t *testing.T, key *rsa.PrivateKey, alg string, claims map[string]any) string {
	t.Helper()
	input := jwsSigningInput(t, map[string]any{"alg": alg, "typ": "JWT", "kid": "key-1"}, claims)
	digest := sha256.Sum256([]byte(input))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign %s: %v", alg, err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(signature)
}

// signNone builds an unsecured JWS: the header says alg none and the signature
// segment is empty.
func signNone(t *testing.T, claims map[string]any) string {
	t.Helper()
	return jwsSigningInput(t, map[string]any{"alg": "none", "typ": "JWT"}, claims) + "."
}

func jwsTestClaims(issuer string, audience any, expires time.Time) map[string]any {
	return map[string]any{
		"sub":                "user-1",
		"iss":                issuer,
		"aud":                audience,
		"preferred_username": "alice",
		"email":              "alice@example.com",
		"iat":                float64(time.Now().Add(-time.Minute).Unix()),
		"exp":                float64(expires.Unix()),
	}
}

func TestVerifyJWTWithJWKS(t *testing.T) {
	key := generateTestRSAKey(t)
	server := newJWKSServer(t, rsaJWK("key-1", "RS256", &key.PublicKey))
	client := NewJWKSClient(JWKSOptions{URI: server.URL})

	claims := jwsTestClaims(testIssuer, testAudience, time.Now().Add(time.Hour))
	token := signRS256(t, key, "key-1", claims)

	got, err := VerifyJWT(context.Background(), token, client, testIssuer, testAudience)
	if err != nil {
		t.Fatalf("VerifyJWT returned an error for a valid token: %v", err)
	}
	if got["sub"] != "user-1" {
		t.Fatalf("claims[sub] = %v, want user-1", got["sub"])
	}
	if got["preferred_username"] != "alice" {
		t.Fatalf("claims[preferred_username] = %v, want alice", got["preferred_username"])
	}
	if fetches := server.fetchCount(); fetches != 1 {
		t.Fatalf("JWKS fetches = %d, want 1", fetches)
	}

	// The document is cached, so a second verification must not refetch it.
	if _, err := VerifyJWT(context.Background(), token, client, testIssuer, testAudience); err != nil {
		t.Fatalf("second VerifyJWT returned an error: %v", err)
	}
	if fetches := server.fetchCount(); fetches != 1 {
		t.Fatalf("JWKS fetches after a cached verification = %d, want 1", fetches)
	}

	// DecodeJWTUnverified is diagnostic only and must still read the header.
	header, decoded, err := DecodeJWTUnverified(token)
	if err != nil {
		t.Fatalf("DecodeJWTUnverified returned an error: %v", err)
	}
	if header["alg"] != "RS256" {
		t.Fatalf("header[alg] = %v, want RS256", header["alg"])
	}
	if decoded["sub"] != "user-1" {
		t.Fatalf("decoded[sub] = %v, want user-1", decoded["sub"])
	}
}

// TestVerifyJWTWithPS256 covers the algorithm the Node verifier accepts and the
// Manager's Go verifier did not: a Keycloak realm that signs with PS256 worked
// in Node and failed here.
func TestVerifyJWTWithPS256(t *testing.T) {
	key := generateTestRSAKey(t)
	server := newJWKSServer(t, rsaJWK("key-1", "PS256", &key.PublicKey))
	client := NewJWKSClient(JWKSOptions{URI: server.URL})

	token := signPS256(t, key, "key-1", jwsTestClaims(testIssuer, testAudience, time.Now().Add(time.Hour)))
	got, err := VerifyJWT(context.Background(), token, client, testIssuer, testAudience)
	if err != nil {
		t.Fatalf("VerifyJWT returned an error for a valid PS256 token: %v", err)
	}
	if got["sub"] != "user-1" {
		t.Fatalf("claims[sub] = %v, want user-1", got["sub"])
	}

	// A tampered PS signature must not verify.
	tampered := token[:len(token)-4] + "AAAA"
	if _, err := VerifyJWT(context.Background(), tampered, client, testIssuer, testAudience); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("VerifyJWT error = %v, want ErrInvalidSignature", err)
	}
}

func TestVerifyJWTWithECKey(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate EC key: %v", err)
	}
	server := newJWKSServer(t, ecJWK("ec-1", &key.PublicKey))
	client := NewJWKSClient(JWKSOptions{URI: server.URL})

	token := signES256(t, key, "ec-1", jwsTestClaims(testIssuer, testAudience, time.Now().Add(time.Hour)))
	got, err := VerifyJWT(context.Background(), token, client, testIssuer, testAudience)
	if err != nil {
		t.Fatalf("VerifyJWT returned an error for a valid ES256 token: %v", err)
	}
	if got["sub"] != "user-1" {
		t.Fatalf("claims[sub] = %v, want user-1", got["sub"])
	}
}

// TestVerifyJWTRejectsAlgorithmsOutsideTheContract pins the accepted algorithm
// set to the one jose is given in packages/keycloak-identity. RS384/RS512 used
// to verify here while Node rejected them: accepting more than the contract is a
// silent relaxation, not a feature.
func TestVerifyJWTRejectsAlgorithmsOutsideTheContract(t *testing.T) {
	key := generateTestRSAKey(t)
	server := newJWKSServer(t, rsaJWK("key-1", "", &key.PublicKey))
	client := NewJWKSClient(JWKSOptions{URI: server.URL})
	claims := jwsTestClaims(testIssuer, testAudience, time.Now().Add(time.Hour))

	for _, alg := range []string{"RS384", "RS512", "ES384", "ES512", "HS256", "none", ""} {
		token := signWithAlgorithm(t, key, alg, claims)
		if _, err := VerifyJWT(context.Background(), token, client, testIssuer, testAudience); !errors.Is(err, ErrUnsupportedAlgorithm) {
			t.Errorf("alg %q: error = %v, want ErrUnsupportedAlgorithm", alg, err)
		}
	}
	if fetches := server.fetchCount(); fetches != 0 {
		t.Fatalf("a rejected algorithm must not fetch the JWKS document, got %d fetches", fetches)
	}
}

func TestVerifyJWTRejectsExpiredToken(t *testing.T) {
	key := generateTestRSAKey(t)
	server := newJWKSServer(t, rsaJWK("key-1", "RS256", &key.PublicKey))
	client := NewJWKSClient(JWKSOptions{URI: server.URL})

	token := signRS256(t, key, "key-1", jwsTestClaims(testIssuer, testAudience, time.Now().Add(-time.Minute)))
	_, err := VerifyJWT(context.Background(), token, client, testIssuer, testAudience)
	if !errors.Is(err, ErrTokenExpired) {
		t.Fatalf("VerifyJWT error = %v, want ErrTokenExpired", err)
	}
}

func TestVerifyJWTRejectsFutureNotBefore(t *testing.T) {
	key := generateTestRSAKey(t)
	server := newJWKSServer(t, rsaJWK("key-1", "RS256", &key.PublicKey))
	client := NewJWKSClient(JWKSOptions{URI: server.URL})

	claims := jwsTestClaims(testIssuer, testAudience, time.Now().Add(time.Hour))
	claims["nbf"] = float64(time.Now().Add(time.Hour).Unix())
	token := signRS256(t, key, "key-1", claims)

	_, err := VerifyJWT(context.Background(), token, client, testIssuer, testAudience)
	if !errors.Is(err, ErrTokenNotYetValid) {
		t.Fatalf("VerifyJWT error = %v, want ErrTokenNotYetValid", err)
	}
}

func TestVerifyJWTRejectsTokenSignedByAnotherKey(t *testing.T) {
	trusted := generateTestRSAKey(t)
	attacker := generateTestRSAKey(t)
	server := newJWKSServer(t, rsaJWK("key-1", "RS256", &trusted.PublicKey))
	client := NewJWKSClient(JWKSOptions{URI: server.URL})

	// Same kid, different private key: the signature must not verify.
	token := signRS256(t, attacker, "key-1", jwsTestClaims(testIssuer, testAudience, time.Now().Add(time.Hour)))
	_, err := VerifyJWT(context.Background(), token, client, testIssuer, testAudience)
	if !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("VerifyJWT error = %v, want ErrInvalidSignature", err)
	}
}

func TestVerifyJWTRejectsAlgNone(t *testing.T) {
	key := generateTestRSAKey(t)
	server := newJWKSServer(t, rsaJWK("key-1", "RS256", &key.PublicKey))
	client := NewJWKSClient(JWKSOptions{URI: server.URL})

	token := signNone(t, jwsTestClaims(testIssuer, testAudience, time.Now().Add(time.Hour)))
	if _, err := VerifyJWT(context.Background(), token, client, testIssuer, testAudience); !errors.Is(err, ErrUnsupportedAlgorithm) {
		t.Fatalf("VerifyJWT error = %v, want ErrUnsupportedAlgorithm", err)
	}
	if fetches := server.fetchCount(); fetches != 0 {
		t.Fatalf("an unsecured token must not fetch the JWKS document, got %d fetches", fetches)
	}

	// The diagnostics decoder still reads the unverified token.
	header, _, err := DecodeJWTUnverified(token)
	if err != nil {
		t.Fatalf("DecodeJWTUnverified returned an error: %v", err)
	}
	if header["alg"] != "none" {
		t.Fatalf("header[alg] = %v, want none", header["alg"])
	}
}

func TestVerifyJWTIssuerAndAudienceChecks(t *testing.T) {
	key := generateTestRSAKey(t)
	server := newJWKSServer(t, rsaJWK("key-1", "RS256", &key.PublicKey))
	client := NewJWKSClient(JWKSOptions{URI: server.URL})
	ctx := context.Background()

	// aud as an array, as Keycloak emits it for a client with several audiences.
	claims := jwsTestClaims(testIssuer, []any{"account", testAudience}, time.Now().Add(time.Hour))
	token := signRS256(t, key, "key-1", claims)

	if _, err := VerifyJWT(ctx, token, client, testIssuer, testAudience); err != nil {
		t.Fatalf("a matching issuer and audience must verify: %v", err)
	}
	if _, err := VerifyJWT(ctx, token, client, "https://other.example.com", testAudience); !errors.Is(err, ErrIssuerMismatch) {
		t.Fatalf("VerifyJWT error = %v, want ErrIssuerMismatch", err)
	}
	if _, err := VerifyJWT(ctx, token, client, testIssuer, "another-api"); !errors.Is(err, ErrAudienceMismatch) {
		t.Fatalf("VerifyJWT error = %v, want ErrAudienceMismatch", err)
	}

	// aud as a single string must behave the same way.
	single := signRS256(t, key, "key-1", jwsTestClaims(testIssuer, testAudience, time.Now().Add(time.Hour)))
	if _, err := VerifyJWT(ctx, single, client, testIssuer, testAudience); err != nil {
		t.Fatalf("a string audience must verify: %v", err)
	}
	if _, err := VerifyJWT(ctx, single, client, testIssuer, "another-api"); !errors.Is(err, ErrAudienceMismatch) {
		t.Fatalf("VerifyJWT error = %v, want ErrAudienceMismatch", err)
	}

	// With no expectation configured, the checks are skipped entirely.
	if _, err := VerifyJWT(ctx, token, client, "", ""); err != nil {
		t.Fatalf("an unconfigured issuer and audience must not be checked: %v", err)
	}
}

// TestVerifyJWTStopsRefetchingUnknownKidsAtTheCooldown pins the bound that keeps
// unauthenticated traffic from driving JWKS downloads.
//
// The key id is read from the token and the token is rejected before its
// signature is checked, so without a cooldown an attacker chooses the key id and
// pays nothing: one outbound request to Keycloak per request to the Gateway. Node
// gets this bound from jose's cooldownDuration (30 seconds).
func TestVerifyJWTStopsRefetchingUnknownKidsAtTheCooldown(t *testing.T) {
	key := generateTestRSAKey(t)
	server := newJWKSServer(t, rsaJWK("key-1", "RS256", &key.PublicKey))
	client := NewJWKSClient(JWKSOptions{URI: server.URL})
	ctx := context.Background()

	// Drive the client's clock so the cooldown and the cache TTL are deterministic.
	now := time.Now()
	client.now = func() time.Time { return now }

	claims := jwsTestClaims(testIssuer, testAudience, time.Now().Add(time.Hour))
	if _, err := VerifyJWT(ctx, signRS256(t, key, "key-1", claims), client, testIssuer, testAudience); err != nil {
		t.Fatalf("VerifyJWT returned an error for a valid token: %v", err)
	}
	if fetches := server.fetchCount(); fetches != 1 {
		t.Fatalf("JWKS fetches = %d, want 1", fetches)
	}

	// Twenty invented key ids inside the cooldown: the initial fetch stays the only
	// one, so none of them reached Keycloak.
	for index := 0; index < 20; index++ {
		unknown := signRS256(t, key, fmt.Sprintf("invented-%d", index), claims)
		if _, err := VerifyJWT(ctx, unknown, client, testIssuer, testAudience); !errors.Is(err, ErrUnknownKey) {
			t.Fatalf("VerifyJWT error = %v, want ErrUnknownKey", err)
		}
	}
	if fetches := server.fetchCount(); fetches != 1 {
		t.Fatalf("JWKS fetches after 20 unknown key ids within the cooldown = %d, want 1", fetches)
	}

	// Past the cooldown a new key id may force a rotation check, and does: a key
	// rotated in the meantime is picked up without a restart.
	now = now.Add(31 * time.Second)
	rotated := generateTestRSAKey(t)
	server.rotate(rsaJWK("key-2", "RS256", &rotated.PublicKey))
	if _, err := VerifyJWT(ctx, signRS256(t, rotated, "key-2", claims), client, testIssuer, testAudience); err != nil {
		t.Fatalf("VerifyJWT did not pick up the rotated key after the cooldown: %v", err)
	}
	if fetches := server.fetchCount(); fetches != 2 {
		t.Fatalf("JWKS fetches after the cooldown = %d, want 2", fetches)
	}
}

func TestVerifyJWTPicksUpRotatedKey(t *testing.T) {
	first := generateTestRSAKey(t)
	second := generateTestRSAKey(t)
	server := newJWKSServer(t, rsaJWK("key-1", "RS256", &first.PublicKey))
	client := NewJWKSClient(JWKSOptions{URI: server.URL})
	ctx := context.Background()

	now := time.Now()
	client.now = func() time.Time { return now }

	claims := jwsTestClaims(testIssuer, testAudience, time.Now().Add(time.Hour))
	if _, err := VerifyJWT(ctx, signRS256(t, first, "key-1", claims), client, testIssuer, testAudience); err != nil {
		t.Fatalf("VerifyJWT returned an error for a valid token: %v", err)
	}

	// Keycloak rotated the signing key. The new key id forces a refetch once the
	// cooldown has passed; inside it the token is rejected without an outbound
	// request (TestVerifyJWTStopsRefetchingUnknownKidsAtTheCooldown).
	now = now.Add(31 * time.Second)
	server.rotate(rsaJWK("key-2", "RS256", &second.PublicKey))
	if _, err := VerifyJWT(ctx, signRS256(t, second, "key-2", claims), client, testIssuer, testAudience); err != nil {
		t.Fatalf("VerifyJWT did not pick up the rotated key: %v", err)
	}
	if fetches := server.fetchCount(); fetches != 2 {
		t.Fatalf("JWKS fetches = %d, want 2", fetches)
	}
}

func TestVerifyJWTRejectsMissingIdentityClaims(t *testing.T) {
	key := generateTestRSAKey(t)
	server := newJWKSServer(t, rsaJWK("key-1", "RS256", &key.PublicKey))
	client := NewJWKSClient(JWKSOptions{URI: server.URL})
	ctx := context.Background()

	claims := jwsTestClaims(testIssuer, testAudience, time.Now().Add(time.Hour))
	delete(claims, "iss")
	token := signRS256(t, key, "key-1", claims)

	// The issuer is checked, so an empty iss fails the issuer comparison first.
	if _, err := VerifyJWT(ctx, token, client, testIssuer, testAudience); err == nil {
		t.Fatal("a token without iss must not verify")
	}
	// Without an expected issuer the missing iss is the reason.
	if _, err := VerifyJWT(ctx, token, client, "", ""); !errors.Is(err, ErrMissingIdentityClaims) {
		t.Fatalf("VerifyJWT error = %v, want ErrMissingIdentityClaims", err)
	}
}

// TestVerifyJWTIgnoresEncryptionKeys pins jose's `use === undefined || use ===
// "sig"` rule: a key the IdP published for encryption must never verify a
// signature, even when it is the only key the document holds.
func TestVerifyJWTIgnoresEncryptionKeys(t *testing.T) {
	key := generateTestRSAKey(t)
	encryptionKey := rsaJWK("key-1", "RS256", &key.PublicKey)
	encryptionKey.Use = "enc"
	server := newJWKSServer(t, encryptionKey)
	client := NewJWKSClient(JWKSOptions{URI: server.URL})

	// Give the client a fresh document so the first lookup cannot refetch past
	// the cooldown and find a different answer.
	claims := jwsTestClaims(testIssuer, testAudience, time.Now().Add(time.Hour))
	token := signRS256(t, key, "key-1", claims)
	if _, err := VerifyJWT(context.Background(), token, client, testIssuer, testAudience); !errors.Is(err, ErrUnknownKey) {
		t.Fatalf("VerifyJWT error = %v, want ErrUnknownKey: a use=enc key must not verify a signature", err)
	}
	if fetches := server.fetchCount(); fetches != 1 {
		t.Fatalf("JWKS fetches = %d, want 1: the forced-refetch is inside the cooldown", fetches)
	}
}

// TestVerifyJWTRejectsShortRSAKeys pins jose's minRsaBits (2048): a hijacked
// JWKS_URI must not be able to downgrade the signature check to a factorable key.
func TestVerifyJWTRejectsShortRSAKeys(t *testing.T) {
	weak, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatalf("generate 1024-bit RSA key: %v", err)
	}
	server := newJWKSServer(t, rsaJWK("key-1", "RS256", &weak.PublicKey))
	client := NewJWKSClient(JWKSOptions{URI: server.URL})

	claims := jwsTestClaims(testIssuer, testAudience, time.Now().Add(time.Hour))
	token := signRS256(t, weak, "key-1", claims)
	if _, err := VerifyJWT(context.Background(), token, client, testIssuer, testAudience); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("VerifyJWT error = %v, want ErrInvalidSignature for a 1024-bit modulus", err)
	}
}

// TestVerifyJWTRejectsAmbiguousMatchingKeys pins jose's single-match rule,
// which this package used to invert.
//
// createLocalJWKSet filters a document down to the keys usable for the algorithm
// and, when more than one is left, throws JWKSMultipleMatchingKeys; the
// TypeScript verifier called jwtVerify with no try/catch, so the platform
// REJECTED such a token. An earlier version of this package instead tried every
// candidate "as jose does", which accepted a token signed by ANY key the
// document published for the algorithm — with a leaked older key still in the
// set, that makes a retired key a valid signing key again. The comment that
// justified the loop had the divergence backwards.
func TestVerifyJWTRejectsAmbiguousMatchingKeys(t *testing.T) {
	signer := generateTestRSAKey(t)
	other := generateTestRSAKey(t)
	claims := jwsTestClaims(testIssuer, testAudience, time.Now().Add(time.Hour))

	t.Run("two usable keys and no kid", func(t *testing.T) {
		server := newJWKSServer(t,
			rsaJWK("older", "RS256", &other.PublicKey),
			rsaJWK("newer", "RS256", &signer.PublicKey),
		)
		client := NewJWKSClient(JWKSOptions{URI: server.URL})

		// No kid in the header: both keys are candidates.
		token := signRS256(t, signer, "", claims)
		if _, err := VerifyJWT(context.Background(), token, client, testIssuer, testAudience); !errors.Is(err, ErrMultipleMatchingKeys) {
			t.Fatalf("VerifyJWT error = %v, want ErrMultipleMatchingKeys", err)
		}
		// The ambiguity is decided from the matched document, so the rejection
		// costs no extra fetch (jose reloads only for JWKSNoMatchingKey).
		if fetches := server.fetchCount(); fetches != 1 {
			t.Fatalf("JWKS fetches = %d, want 1", fetches)
		}
	})

	t.Run("two usable keys share the kid", func(t *testing.T) {
		server := newJWKSServer(t,
			rsaJWK("key-1", "RS256", &other.PublicKey),
			rsaJWK("key-1", "RS256", &signer.PublicKey),
		)
		client := NewJWKSClient(JWKSOptions{URI: server.URL})

		token := signRS256(t, signer, "key-1", claims)
		if _, err := VerifyJWT(context.Background(), token, client, testIssuer, testAudience); !errors.Is(err, ErrMultipleMatchingKeys) {
			t.Fatalf("VerifyJWT error = %v, want ErrMultipleMatchingKeys", err)
		}
	})

	// A single usable key still verifies: the rule rejects ambiguity, not a
	// document that happens to hold more than one key.
	t.Run("a single usable key verifies", func(t *testing.T) {
		encryptionKey := rsaJWK("enc-1", "RS256", &other.PublicKey)
		encryptionKey.Use = "enc"
		server := newJWKSServer(t, encryptionKey, rsaJWK("key-1", "RS256", &signer.PublicKey))
		client := NewJWKSClient(JWKSOptions{URI: server.URL})

		token := signRS256(t, signer, "key-1", claims)
		got, err := VerifyJWT(context.Background(), token, client, testIssuer, testAudience)
		if err != nil {
			t.Fatalf("VerifyJWT returned an error for a token with exactly one candidate key: %v", err)
		}
		if got["sub"] != "user-1" {
			t.Fatalf("claims[sub] = %v, want user-1", got["sub"])
		}
	})
}

// TestVerifyJWTEnforcesKeyOps pins the piece of jose's isUsableJWK this client
// was missing: `key_ops` must be absent, or an array of unique strings that
// contains "verify".
//
// A realm can publish the signing half of a pair (`["sign"]`) or a wrapping key
// (`["encrypt"]`). Ignoring the member verified signatures with a key the IdP
// published for another purpose, which is the same "not usable for this
// operation" rule as `use`.
func TestVerifyJWTEnforcesKeyOps(t *testing.T) {
	signer := generateTestRSAKey(t)
	claims := jwsTestClaims(testIssuer, testAudience, time.Now().Add(time.Hour))

	cases := []struct {
		name    string
		keyOps  string
		wantErr bool
	}{
		{"encrypt only", `["encrypt"]`, true},
		{"sign only", `["sign"]`, true},
		{"present but empty", `[]`, true},
		{"explicit null", `null`, true},
		{"not an array", `"verify"`, true},
		{"duplicate verify", `["verify","verify"]`, true},
		{"non-string operation", `["verify",1]`, true},
		{"verify", `["verify"]`, false},
		{"verify alongside sign", `["sign","verify"]`, false},
		{"absent", "", false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			key := rsaJWK("key-1", "RS256", &signer.PublicKey)
			if testCase.keyOps != "" {
				key.KeyOps = json.RawMessage(testCase.keyOps)
			}
			server := newJWKSServer(t, key)
			client := NewJWKSClient(JWKSOptions{URI: server.URL})

			token := signRS256(t, signer, "key-1", claims)
			_, err := VerifyJWT(context.Background(), token, client, testIssuer, testAudience)
			if testCase.wantErr {
				if !errors.Is(err, ErrUnknownKey) {
					t.Fatalf("VerifyJWT error = %v, want ErrUnknownKey for key_ops %s", err, testCase.keyOps)
				}
				return
			}
			if err != nil {
				t.Fatalf("VerifyJWT returned an error for key_ops %s: %v", testCase.keyOps, err)
			}
		})
	}
}

// TestVerifyJWTEnforcesExt pins the ext half of jose's isUsableJWK: the member
// must be absent or a boolean, and a key whose ext is any other JSON type is
// skipped rather than failing the whole document.
func TestVerifyJWTEnforcesExt(t *testing.T) {
	signer := generateTestRSAKey(t)
	claims := jwsTestClaims(testIssuer, testAudience, time.Now().Add(time.Hour))

	cases := []struct {
		name    string
		ext     string
		wantErr bool
	}{
		{"absent", "", false},
		{"true", `true`, false},
		{"false", `false`, false},
		{"string", `"true"`, true},
		{"number", `1`, true},
		{"null", `null`, true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			key := rsaJWK("key-1", "RS256", &signer.PublicKey)
			if testCase.ext != "" {
				key.Ext = json.RawMessage(testCase.ext)
			}
			server := newJWKSServer(t, key)
			client := NewJWKSClient(JWKSOptions{URI: server.URL})

			token := signRS256(t, signer, "key-1", claims)
			_, err := VerifyJWT(context.Background(), token, client, testIssuer, testAudience)
			if testCase.wantErr {
				if !errors.Is(err, ErrUnknownKey) {
					t.Fatalf("VerifyJWT error = %v, want ErrUnknownKey for ext %s", err, testCase.ext)
				}
				return
			}
			if err != nil {
				t.Fatalf("VerifyJWT returned an error for ext %s: %v", testCase.ext, err)
			}
		})
	}
}

// TestJWKSClientDoesNotFollowRedirects pins jose's `redirect: "manual"`: a 3xx is
// not a JWKS document, and following it would let a hijacked JWKS_URI point the
// verifier at keys the attacker chose.
func TestJWKSClientDoesNotFollowRedirects(t *testing.T) {
	key := generateTestRSAKey(t)
	real := newJWKSServer(t, rsaJWK("key-1", "RS256", &key.PublicKey))

	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, real.URL, http.StatusFound)
	}))
	t.Cleanup(redirect.Close)

	client := NewJWKSClient(JWKSOptions{URI: redirect.URL})
	claims := jwsTestClaims(testIssuer, testAudience, time.Now().Add(time.Hour))
	token := signRS256(t, key, "key-1", claims)
	if _, err := VerifyJWT(context.Background(), token, client, testIssuer, testAudience); !errors.Is(err, ErrJWKSUnavailable) {
		t.Fatalf("VerifyJWT error = %v, want ErrJWKSUnavailable: a 302 must not be followed", err)
	}
	if fetches := real.fetchCount(); fetches != 0 {
		t.Fatalf("the redirect target was fetched %d times, want 0", fetches)
	}
}
