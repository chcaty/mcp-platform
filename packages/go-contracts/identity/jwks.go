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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

	// fetchGate serializes downloads while allowing canceled waiters to leave.
	fetchGate chan struct{}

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
		fetchGate:  make(chan struct{}, 1),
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

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case c.fetchGate <- struct{}{}:
		defer func() { <-c.fetchGate }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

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

// copyKeys returns a defensive copy so callers cannot mutate the cache.
func copyKeys(keys []JWK) []JWK {
	out := make([]JWK, len(keys))
	for index, key := range keys {
		out[index] = key
		out[index].KeyOps = bytes.Clone(key.KeyOps)
		out[index].Ext = bytes.Clone(key.Ext)
	}
	return out
}
