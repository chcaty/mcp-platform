// Package identity implements the identity contract both Go services share:
// Keycloak JWKS verification, trusted-gateway token decoding, claim mapping and
// the anonymous/development/intranet identities.
//
// It mirrors packages/keycloak-identity on the TypeScript side, which the Node
// Gateway and Manager both import. Keeping one Go implementation means the two
// services can never verify tokens differently, which is exactly the drift the
// Gateway had when its keyfunc was still a stub.
package identity

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Defaults for JWKS fetching. They mirror the bounds the Manager has always
// applied to Keycloak key discovery, except where noted.
const (
	// defaultJWKSCacheTTL is shorter than jose's cacheMaxAge default (10m): a
	// revoked key stops being accepted sooner, at the cost of one extra fetch per
	// five minutes.
	defaultJWKSCacheTTL = 5 * time.Minute
	// defaultJWKSCooldown is jose's cooldownDuration default (30s).
	defaultJWKSCooldown = 30 * time.Second
	// defaultJWKSHTTPTimeout is jose's timeoutDuration default (5s).
	defaultJWKSHTTPTimeout = 5 * time.Second
	maxJWKSResponseBytes   = 4 << 20
	// minRSAKeyBits is jose's minRsaBits: a shorter modulus is not a key any
	// conformant IdP issues, and accepting one would let a hijacked JWKS_URI
	// downgrade the signature check to something factorable.
	minRSAKeyBits = 2048
)

// Verification failures. Callers may match them with errors.Is; the wrapped
// message never contains the token.
var (
	// ErrTokenMalformed reports a compact JWS that cannot be parsed.
	ErrTokenMalformed = errors.New("jwt: malformed compact JWS")
	// ErrUnsupportedAlgorithm reports a missing, "none", or unaccepted alg.
	ErrUnsupportedAlgorithm = errors.New("jwt: unsupported signing algorithm")
	// ErrUnknownKey reports that no JWKS key matches the token key id.
	ErrUnknownKey = errors.New("jwt: no JWKS key matches the token key id")
	// ErrMultipleMatchingKeys reports that more than one JWKS key matches the
	// token, which is ambiguous: jose's createLocalJWKSet throws
	// JWKSMultipleMatchingKeys and the token is refused rather than verified
	// against whichever key happens to work. Trying every candidate instead
	// accepts a token signed by ANY key the document holds for the algorithm,
	// which is the signature-confusion footgun the single-match rule closes.
	ErrMultipleMatchingKeys = errors.New("jwt: multiple JWKS keys match the token")
	// ErrInvalidSignature reports a signature that does not verify.
	ErrInvalidSignature = errors.New("jwt: signature verification failed")
	// ErrTokenExpired reports an exp in the past.
	ErrTokenExpired = errors.New("jwt: token is expired")
	// ErrTokenNotYetValid reports an nbf in the future.
	ErrTokenNotYetValid = errors.New("jwt: token is not valid yet")
	// ErrIssuerMismatch reports an iss that is not the expected issuer.
	ErrIssuerMismatch = errors.New("jwt: issuer mismatch")
	// ErrAudienceMismatch reports an aud that does not contain the expected audience.
	ErrAudienceMismatch = errors.New("jwt: audience mismatch")
	// ErrMissingIdentityClaims reports a token without the sub and iss claims
	// every platform identity needs. Both services reject the same tokens.
	ErrMissingIdentityClaims = errors.New("jwt: token is missing sub or iss")
	// ErrJWKSUnavailable reports a JWKS document that could not be fetched.
	ErrJWKSUnavailable = errors.New("jwks: document unavailable")
)

// jwsAlgorithms are the signature algorithms this client accepts. The set is
// deliberately identical to the `algorithms` option the Node verifier passes to
// jose — ["RS256", "PS256", "ES256"] — so a token one implementation accepts can
// never be refused by the other, in either direction.
//
// "none" is absent by construction: an unsecured JWS is never valid. The RS384 /
// RS512 / ES384 / ES512 variants the Manager accepted before this package was
// shared are absent too: jose would have rejected them, so accepting them here
// would have been a silent relaxation rather than a feature.
var jwsAlgorithms = map[string]bool{
	"RS256": true,
	"PS256": true,
	"ES256": true,
}

// JWK is one JSON Web Key from a JWKS document.
//
// KeyOps and Ext stay as received rather than being decoded into a []string and
// a *bool, because jose treats a member of the wrong JSON type as "this key is
// not usable" and keeps the other keys of the document, while a typed field
// would fail the whole JWKS decode instead: one malformed key in a Keycloak
// document (a `key_ops` sent as a string, an `ext` sent as "true") would then
// take down every token. The eligibility check reads them (keySupportsAlgorithm
// and its helpers).
type JWK struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	// KeyOps is the JWK `key_ops` member. jose's isUsableJWK requires it to be
	// absent, or an array of unique strings containing "verify"; a key published
	// for signing ("sign") or encryption ("encrypt") must never verify a
	// signature.
	KeyOps json.RawMessage `json:"key_ops,omitempty"`
	// Ext is the JWK `ext` member, which jose requires to be absent or a
	// boolean.
	Ext json.RawMessage `json:"ext,omitempty"`
	Alg string          `json:"alg"`
	N   string          `json:"n"`
	E   string          `json:"e"`
	Crv string          `json:"crv"`
	X   string          `json:"x"`
	Y   string          `json:"y"`
}

// JWKSClient fetches and caches a JWKS document.
//
// The cache is what keeps Keycloak out of the request path: a document is reused
// for CacheTTL, and a token naming an unknown key id forces one refetch so key
// rotation is picked up without a restart — but at most one per Cooldown. That
// bound is the point: the token is rejected before its signature is checked, so
// without it anyone could drive an outbound fetch per request by inventing key
// ids. Node gets the same protection from `jose`'s createRemoteJWKSet, whose
// cooldownDuration defaults to 30 seconds.
//
// One client must be shared by every authenticator a process builds. The
// Gateway rebuilds its authenticator whenever the Manager publishes a new
// snapshot, so constructing a client per authenticator would refetch the key
// set on every poll.
type JWKSClient struct {
	uri        string
	cacheTTL   time.Duration
	cooldown   time.Duration
	httpClient *http.Client

	// now is the clock the cache and the cooldown read. It is time.Now except in
	// tests, which need to move past a cooldown without sleeping.
	now func() time.Time

	// fetchMu serialises downloads so a burst of requests cannot stampede the
	// JWKS endpoint.
	fetchMu sync.Mutex

	mu        sync.RWMutex
	keys      []JWK
	fetchedAt time.Time
	// lastFetch is when a download last SUCCEEDED, which is what the cooldown is
	// measured from (jose updates its timestamp in the fetch success path only).
	lastFetch time.Time
}

// JWKSOptions configures a JWKSClient.
type JWKSOptions struct {
	// URI is the JWKS endpoint, e.g. https://keycloak/realms/x/protocol/openid-connect/certs
	URI string
	// CacheTTL bounds how long a fetched document is reused. Zero means 5m.
	CacheTTL time.Duration
	// Cooldown bounds how often a token with an unknown key id may force a
	// refetch. Zero means 30s, matching jose's cooldownDuration default.
	Cooldown time.Duration
	// HTTPClient overrides the default client (tests).
	HTTPClient *http.Client
}

// NewJWKSClient creates a client for one JWKS endpoint. It performs no I/O; the
// first Keys call fetches the document.
func NewJWKSClient(options JWKSOptions) *JWKSClient {
	ttl := options.CacheTTL
	if ttl <= 0 {
		ttl = defaultJWKSCacheTTL
	}
	cooldown := options.Cooldown
	if cooldown <= 0 {
		cooldown = defaultJWKSCooldown
	}
	client := options.HTTPClient
	if client == nil {
		client = &http.Client{
			Timeout: defaultJWKSHTTPTimeout,
			// jose fetches the document with `redirect: "manual"`: a 3xx is not a
			// JWKS, and following one would let a hijacked JWKS_URI point the
			// verifier at keys the attacker chose.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &JWKSClient{
		uri:        strings.TrimSpace(options.URI),
		cacheTTL:   ttl,
		cooldown:   cooldown,
		httpClient: client,
		now:        time.Now,
	}
}

// URI returns the JWKS endpoint this client reads.
func (c *JWKSClient) URI() string { return c.uri }

// Keys returns the cached-or-fetched key set.
func (c *JWKSClient) Keys(ctx context.Context) ([]JWK, error) {
	return c.keySet(ctx, false)
}

// keySet returns the key set, refetching when the cache is stale. A forced call
// additionally performs one download, which is how an unknown key id triggers a
// rotation check — subject to the cooldown, so unauthenticated traffic cannot
// drive one outbound fetch per request.
func (c *JWKSClient) keySet(ctx context.Context, force bool) ([]JWK, error) {
	if !force {
		if keys, ok := c.cached(); ok {
			return keys, nil
		}
	}

	c.fetchMu.Lock()
	defer c.fetchMu.Unlock()

	// Another caller may have refreshed while this one waited for the lock.
	if !force {
		if keys, ok := c.cached(); ok {
			return keys, nil
		}
	} else if c.coolingDown() {
		// jose's cooldownDuration: a key id the document does not contain may only
		// force another download once the cooldown has passed. Hand back the
		// cached keys — when they are still fresh — so the caller rejects the token
		// without an outbound request. A stale cache still refetches, exactly as
		// jose reloads before key selection.
		if keys, ok := c.cached(); ok {
			return keys, nil
		}
	}

	keys, err := c.download(ctx)
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	c.keys = keys
	c.fetchedAt = c.now()
	c.lastFetch = c.fetchedAt
	c.mu.Unlock()

	return copyKeys(keys), nil
}

// coolingDown reports whether a forced refetch is still inside the cooldown.
// A client that has never fetched successfully is not cooling down: the first
// caller must be able to reach the endpoint.
func (c *JWKSClient) coolingDown() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.lastFetch.IsZero() {
		return false
	}
	return c.now().Sub(c.lastFetch) < c.cooldown
}

// cached returns a copy of the key set when it is still fresh.
func (c *JWKSClient) cached() ([]JWK, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.keys) == 0 || c.now().Sub(c.fetchedAt) >= c.cacheTTL {
		return nil, false
	}
	return copyKeys(c.keys), true
}

// download fetches and decodes the JWKS document.
func (c *JWKSClient) download(ctx context.Context) ([]JWK, error) {
	if c.uri == "" {
		return nil, fmt.Errorf("%w: no JWKS URI configured", ErrJWKSUnavailable)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.uri, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrJWKSUnavailable, err)
	}
	request.Header.Set("Accept", "application/json")

	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrJWKSUnavailable, err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(io.LimitReader(response.Body, maxJWKSResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrJWKSUnavailable, err)
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: %s returned HTTP %d", ErrJWKSUnavailable, c.uri, response.StatusCode)
	}

	var document struct {
		Keys []JWK `json:"keys"`
	}
	if err := json.Unmarshal(body, &document); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrJWKSUnavailable, err)
	}
	if len(document.Keys) == 0 {
		return nil, fmt.Errorf("%w: %s returned no keys", ErrJWKSUnavailable, c.uri)
	}
	return document.Keys, nil
}

// verifyKeys returns THE key a token was signed with, refetching the document
// once when no key matches so a rotated key is picked up without a restart.
//
// Exactly one key must match, which is what jose does: createLocalJWKSet throws
// JWKSMultipleMatchingKeys as soon as the candidate filter leaves more than one
// key, and the TypeScript verifier called jwtVerify without catching it, so an
// ambiguous key set was REJECTED by the platform this package mirrors. (An
// earlier version of this function claimed the opposite, compared against a
// jose that accepted every candidate, and verified the token against whichever
// candidate matched.) jose only reloads for JWKSNoMatchingKey, so a forced
// refetch happens only when nothing matched.
func (c *JWKSClient) verifyKeys(ctx context.Context, kid, alg string) (JWK, error) {
	keys, err := c.keySet(ctx, false)
	if err != nil {
		return JWK{}, err
	}
	candidates := selectKeys(keys, kid, alg)
	if len(candidates) == 0 {
		keys, err = c.keySet(ctx, true)
		if err != nil {
			return JWK{}, err
		}
		candidates = selectKeys(keys, kid, alg)
	}
	switch len(candidates) {
	case 0:
		return JWK{}, fmt.Errorf("%w: %s", ErrUnknownKey, describeKid(kid))
	case 1:
		return candidates[0], nil
	default:
		return JWK{}, fmt.Errorf("%w: %d keys match %s", ErrMultipleMatchingKeys, len(candidates), describeKid(kid))
	}
}

// VerifyJWT verifies a compact JWS and returns its claims. It supports RS256,
// PS256 and ES256, and checks the issuer and audience when they are configured.
//
// The signature is checked against the keys the JWKS client holds, then the
// registered claims are validated: exp must be in the future, nbf must not be,
// and sub and iss must be present. Token contents are never logged.
func VerifyJWT(ctx context.Context, token string, client *JWKSClient, expectedIssuer string, expectedAudience string) (map[string]any, error) {
	header, claims, signingInput, signature, err := parseCompactJWS(token)
	if err != nil {
		return nil, err
	}

	alg, _ := header["alg"].(string)
	alg = strings.TrimSpace(alg)
	if alg == "" || strings.EqualFold(alg, "none") || !jwsAlgorithms[alg] {
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedAlgorithm, alg)
	}
	if len(signature) == 0 {
		return nil, fmt.Errorf("%w: empty signature", ErrTokenMalformed)
	}
	if client == nil {
		return nil, fmt.Errorf("%w: no JWKS client configured", ErrUnknownKey)
	}

	kid, _ := header["kid"].(string)
	key, err := client.verifyKeys(ctx, kid, alg)
	if err != nil {
		return nil, err
	}
	if err := verifySignature(alg, key, signingInput, signature); err != nil {
		return nil, err
	}
	if err := validateClaims(claims, expectedIssuer, expectedAudience, time.Now()); err != nil {
		return nil, err
	}
	return claims, nil
}

// DecodeJWTUnverified parses a compact JWS without verifying the signature.
// Used only for diagnostics.
func DecodeJWTUnverified(token string) (header map[string]any, claims map[string]any, err error) {
	header, claims, _, _, err = parseCompactJWS(token)
	if err != nil {
		return nil, nil, err
	}
	return header, claims, nil
}

// parseCompactJWS splits and decodes a compact JWS. The signature may be empty:
// an unsecured ("alg":"none") token is rejected later, with a clearer error.
func parseCompactJWS(token string) (header map[string]any, claims map[string]any, signingInput string, signature []byte, err error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 {
		return nil, nil, "", nil, fmt.Errorf("%w: expected 3 segments, got %d", ErrTokenMalformed, len(parts))
	}
	headerBytes, err := decodeSegment(parts[0])
	if err != nil {
		return nil, nil, "", nil, fmt.Errorf("%w: header is not base64url", ErrTokenMalformed)
	}
	claimsBytes, err := decodeSegment(parts[1])
	if err != nil {
		return nil, nil, "", nil, fmt.Errorf("%w: payload is not base64url", ErrTokenMalformed)
	}
	signature, err = decodeSegment(parts[2])
	if err != nil {
		return nil, nil, "", nil, fmt.Errorf("%w: signature is not base64url", ErrTokenMalformed)
	}
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return nil, nil, "", nil, fmt.Errorf("%w: header is not JSON", ErrTokenMalformed)
	}
	if err := json.Unmarshal(claimsBytes, &claims); err != nil {
		return nil, nil, "", nil, fmt.Errorf("%w: payload is not JSON", ErrTokenMalformed)
	}
	return header, claims, parts[0] + "." + parts[1], signature, nil
}

// decodeSegment decodes one base64url JWS segment, tolerating padding.
func decodeSegment(segment string) ([]byte, error) {
	trimmed := strings.TrimRight(segment, "=")
	if trimmed == "" {
		return nil, nil
	}
	return base64.RawURLEncoding.DecodeString(trimmed)
}

// selectKeys returns every JWKS key a token could have been signed with. An
// empty kid accepts every key compatible with the algorithm; an explicit kid
// must match.
//
// It returns a list rather than one key so the caller can tell "exactly one"
// from "more than one": jose's createLocalJWKSet refuses an ambiguous set, so
// verifyKeys rejects the token instead of trying each candidate. Picking the
// first would verify against an arbitrary key; trying all of them would accept
// a token signed by any key the document holds for that algorithm.
func selectKeys(keys []JWK, kid, alg string) []JWK {
	var candidates []JWK
	for _, key := range keys {
		if !keySupportsAlgorithm(key, alg) {
			continue
		}
		if kid != "" && key.Kid != kid {
			continue
		}
		candidates = append(candidates, key)
	}
	return candidates
}

// keySupportsAlgorithm reports whether a JWK can verify a signature of alg.
//
// The first three tests are jose's isUsableJWK, which is the whole eligibility
// contract the TypeScript verifier had: `use === undefined || use === "sig"`, an
// `alg` that either is absent or names this algorithm, and the key_ops/ext rules
// below. A key that fails any of them is not a candidate at all, so it can
// neither verify a signature nor make an otherwise unambiguous key set look
// ambiguous.
func keySupportsAlgorithm(key JWK, alg string) bool {
	// jose's isUsableJWK: `use === undefined || use === "sig"`. A key published
	// for encryption must never verify a signature.
	if key.Use != "" && key.Use != "sig" {
		return false
	}
	if !keyOpsAllowVerify(key.KeyOps) {
		return false
	}
	if !extIsAbsentOrBoolean(key.Ext) {
		return false
	}
	if key.Alg != "" && key.Alg != alg {
		return false
	}
	switch alg {
	case "RS256", "PS256":
		return key.Kty == "RSA" && key.N != "" && key.E != ""
	case "ES256":
		if key.Kty != "EC" {
			return false
		}
		if key.Crv != "" && !strings.EqualFold(key.Crv, "P-256") {
			return false
		}
		return key.X != "" && key.Y != ""
	}
	return false
}

// keyOpsAllowVerify mirrors jose's key_ops rule: the member must be absent, or
// an array of UNIQUE strings that contains "verify".
//
// A present member of any other shape is not usable — including `null`, which is
// not an array (json.Unmarshal into a slice would otherwise accept it silently)
// — and a duplicate operation is refused exactly as `keyOps.indexOf(operation)
// === index` refuses it. The key is then skipped, not the document: see the JWK
// comment.
func keyOpsAllowVerify(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return true
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return false
	}
	operations, ok := decoded.([]any)
	if !ok {
		return false
	}
	seen := make(map[string]bool, len(operations))
	hasVerify := false
	for _, item := range operations {
		operation, ok := item.(string)
		if !ok || seen[operation] {
			return false
		}
		seen[operation] = true
		if operation == "verify" {
			hasVerify = true
		}
	}
	return hasVerify
}

// extIsAbsentOrBoolean mirrors jose's `ext === undefined || typeof ext ==
// "boolean"`: any other JSON type makes the key unusable.
func extIsAbsentOrBoolean(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return true
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return false
	}
	_, ok := decoded.(bool)
	return ok
}

// verifySignature checks a JWS signature with the key the token names.
func verifySignature(alg string, key JWK, signingInput string, signature []byte) error {
	digest := sha256.Sum256([]byte(signingInput))

	switch alg {
	case "RS256", "PS256":
		publicKey, err := key.rsaPublicKey()
		if err != nil {
			return err
		}
		if alg == "PS256" {
			// RFC 7518 fixes the PSS salt length at the digest size, which
			// rsa.PSSSaltLengthEqualsHash expresses.
			options := &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: crypto.SHA256}
			if err := rsa.VerifyPSS(publicKey, crypto.SHA256, digest[:], signature, options); err != nil {
				return fmt.Errorf("%w: %s", ErrInvalidSignature, alg)
			}
			return nil
		}
		if err := rsa.VerifyPKCS1v15(publicKey, crypto.SHA256, digest[:], signature); err != nil {
			return fmt.Errorf("%w: %s", ErrInvalidSignature, alg)
		}
		return nil

	case "ES256":
		publicKey, err := key.ecdsaPublicKey()
		if err != nil {
			return err
		}
		keySize := (publicKey.Curve.Params().BitSize + 7) / 8
		if len(signature) != 2*keySize {
			return fmt.Errorf("%w: %s signature must be %d bytes", ErrInvalidSignature, alg, 2*keySize)
		}
		r := new(big.Int).SetBytes(signature[:keySize])
		s := new(big.Int).SetBytes(signature[keySize:])
		if !ecdsa.Verify(publicKey, digest[:], r, s) {
			return fmt.Errorf("%w: %s", ErrInvalidSignature, alg)
		}
		return nil
	}

	return fmt.Errorf("%w: %q", ErrUnsupportedAlgorithm, alg)
}

// rsaPublicKey decodes the RSA public key of a JWK.
func (k JWK) rsaPublicKey() (*rsa.PublicKey, error) {
	modulus, err := decodeBigInt(k.N)
	if err != nil {
		return nil, fmt.Errorf("%w: RSA modulus is not base64url", ErrTokenMalformed)
	}
	exponent, err := decodeBigInt(k.E)
	if err != nil {
		return nil, fmt.Errorf("%w: RSA exponent is not base64url", ErrTokenMalformed)
	}
	if modulus.Sign() <= 0 || exponent.Sign() <= 0 || exponent.BitLen() > 31 {
		return nil, fmt.Errorf("%w: RSA key parameters are invalid", ErrTokenMalformed)
	}
	if modulus.BitLen() < minRSAKeyBits {
		return nil, fmt.Errorf("%w: RSA modulus is %d bits, want at least %d", ErrInvalidSignature, modulus.BitLen(), minRSAKeyBits)
	}
	return &rsa.PublicKey{N: modulus, E: int(exponent.Int64())}, nil
}

// ecdsaPublicKey decodes the EC public key of a JWK. Only P-256 can occur: it
// is the only curve ES256 names.
func (k JWK) ecdsaPublicKey() (*ecdsa.PublicKey, error) {
	if k.Crv != "" && !strings.EqualFold(k.Crv, "P-256") {
		return nil, fmt.Errorf("%w: curve %q does not match ES256", ErrTokenMalformed, k.Crv)
	}
	x, err := decodeBigInt(k.X)
	if err != nil {
		return nil, fmt.Errorf("%w: EC x is not base64url", ErrTokenMalformed)
	}
	y, err := decodeBigInt(k.Y)
	if err != nil {
		return nil, fmt.Errorf("%w: EC y is not base64url", ErrTokenMalformed)
	}
	curve := elliptic.P256()
	if !curve.IsOnCurve(x, y) {
		return nil, fmt.Errorf("%w: EC point is not on P-256", ErrTokenMalformed)
	}
	return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}, nil
}

// decodeBigInt decodes one base64url unsigned big-endian integer.
func decodeBigInt(value string) (*big.Int, error) {
	raw, err := decodeSegment(value)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, errors.New("empty integer")
	}
	return new(big.Int).SetBytes(raw), nil
}

// validateClaims enforces the registered claims the platform relies on. The
// issuer and audience checks only run when an expectation is configured, but
// sub and iss are always required, which is what `mapClaims` insists on too.
func validateClaims(claims map[string]any, expectedIssuer, expectedAudience string, now time.Time) error {
	subject, _ := claims["sub"].(string)
	issuer, _ := claims["iss"].(string)
	if strings.TrimSpace(subject) == "" || strings.TrimSpace(issuer) == "" {
		return ErrMissingIdentityClaims
	}

	if raw, present := claims["exp"]; present && raw != nil {
		expires, ok := numericDate(raw)
		if !ok {
			return fmt.Errorf("%w: exp is not a numeric date", ErrTokenMalformed)
		}
		if !now.Before(expires) {
			return fmt.Errorf("%w at %s", ErrTokenExpired, expires.UTC().Format(time.RFC3339))
		}
	}
	if raw, present := claims["nbf"]; present && raw != nil {
		notBefore, ok := numericDate(raw)
		if !ok {
			return fmt.Errorf("%w: nbf is not a numeric date", ErrTokenMalformed)
		}
		if now.Before(notBefore) {
			return fmt.Errorf("%w until %s", ErrTokenNotYetValid, notBefore.UTC().Format(time.RFC3339))
		}
	}

	if expectedIssuer != "" && issuer != expectedIssuer {
		return fmt.Errorf("%w: got %q want %q", ErrIssuerMismatch, issuer, expectedIssuer)
	}
	if expectedAudience != "" && !audienceContains(claims["aud"], expectedAudience) {
		return fmt.Errorf("%w: %q is not accepted", ErrAudienceMismatch, expectedAudience)
	}
	return nil
}

// numericDate converts a JSON numeric date (seconds, possibly fractional) to a
// time. It also accepts the integer types a decoded document may carry.
func numericDate(value any) (time.Time, bool) {
	var seconds float64
	switch typed := value.(type) {
	case float64:
		seconds = typed
	case float32:
		seconds = float64(typed)
	case int:
		seconds = float64(typed)
	case int64:
		seconds = float64(typed)
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return time.Time{}, false
		}
		seconds = parsed
	default:
		return time.Time{}, false
	}
	if seconds <= 0 {
		return time.Time{}, false
	}
	whole := int64(seconds)
	fraction := seconds - float64(whole)
	return time.Unix(whole, int64(fraction*float64(time.Second))), true
}

// audienceContains reports whether an aud claim (a string or an array of
// strings) contains want.
func audienceContains(value any, want string) bool {
	switch typed := value.(type) {
	case string:
		return typed == want
	case []any:
		for _, item := range typed {
			if candidate, ok := item.(string); ok && candidate == want {
				return true
			}
		}
	case []string:
		for _, candidate := range typed {
			if candidate == want {
				return true
			}
		}
	}
	return false
}

// describeKid keeps key-id diagnostics readable without echoing a token.
func describeKid(kid string) string {
	if strings.TrimSpace(kid) == "" {
		return "(no kid)"
	}
	return kid
}

// copyKeys returns a defensive copy so callers cannot mutate the cache.
func copyKeys(keys []JWK) []JWK {
	out := make([]JWK, len(keys))
	copy(out, keys)
	return out
}
