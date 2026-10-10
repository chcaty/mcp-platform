package node

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mcp-platform/gateway/internal/config"
)

// --- authentication paths --------------------------------------------------

// jwksHarness serves a JWKS document for one RSA key and signs tokens with it,
// so the authentication tests exercise real signature verification.
type jwksHarness struct {
	server   *httptest.Server
	key      *rsa.PrivateKey
	issuer   string
	audience string
}

func newJWKSHarness(t *testing.T) *jwksHarness {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	h := &jwksHarness{key: key, issuer: "https://keycloak.test/realms/company", audience: "mcp-platform"}
	h.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{{
			"kty": "RSA",
			"kid": "key-1",
			"use": "sig",
			"alg": "RS256",
			"n":   base64.RawURLEncoding.EncodeToString(key.PublicKey.N.Bytes()),
			"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.PublicKey.E)).Bytes()),
		}}})
	}))
	t.Cleanup(h.server.Close)
	return h
}

// configure points a test Gateway at the harness key set.
func (h *jwksHarness) configure(c *config.Config) {
	c.DevAuth = false
	c.KeycloakIssuer = h.issuer
	c.KeycloakAudience = h.audience
	c.KeycloakJWKSURI = h.server.URL
}

// token signs an RS256 token with the harness key.
func (h *jwksHarness) token(t *testing.T, claims map[string]any) string {
	t.Helper()
	if claims == nil {
		claims = map[string]any{}
	}
	base := map[string]any{
		"sub":                "user-1",
		"iss":                h.issuer,
		"aud":                h.audience,
		"preferred_username": "alice",
		"exp":                float64(time.Now().Add(time.Hour).Unix()),
	}
	for k, v := range claims {
		base[k] = v
	}
	header, err := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT", "kid": "key-1"})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(signingInput))
	signature, err := rsa.SignPKCS1v15(rand.Reader, h.key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature)
}

// TestServeKeycloakModeVerifiesRealToken is the end-to-end proof that the
// Gateway verifies a Keycloak token instead of rejecting every one: the
// authenticator's keyfunc used to return "JWKS verification not yet
// implemented" unconditionally.
func TestServeKeycloakModeVerifiesRealToken(t *testing.T) {
	t.Parallel()
	h := newJWKSHarness(t)
	n := newTestNode(t, h.configure)
	downstream := newFakeDownstream(t)
	registerServer(t, n, "srv-1", downstream, true)

	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`

	// A token signed by the published key is accepted, and its claims become
	// the user context handed to the downstream server.
	w := doServe(t, n, http.MethodPost, "/mcp/srv-1", body,
		http.Header{"Authorization": []string{"Bearer " + h.token(t, nil)}})
	if w.Code != http.StatusOK {
		t.Fatalf("valid token status = %d body=%s", w.Code, w.Body.String())
	}
	if !downstreamSawSubject(t, downstream, "user-1") {
		t.Fatalf("verified identity was not forwarded downstream: %+v", downstream.seen())
	}
}

func TestServeKeycloakModeRejectsBadTokens(t *testing.T) {
	t.Parallel()
	h := newJWKSHarness(t)
	n := newTestNode(t, h.configure)
	downstream := newFakeDownstream(t)
	registerServer(t, n, "srv-1", downstream, true)

	valid := h.token(t, nil)
	expired := h.token(t, map[string]any{"exp": float64(time.Now().Add(-time.Minute).Unix())})
	wrongIssuer := h.token(t, map[string]any{"iss": "https://attacker.test"})
	wrongAudience := h.token(t, map[string]any{"aud": "another-api"})
	tampered := valid[:len(valid)-4] + "AAAA"

	for _, tc := range []struct {
		name   string
		header string
	}{
		{"expired", "Bearer " + expired},
		{"wrong issuer", "Bearer " + wrongIssuer},
		{"wrong audience", "Bearer " + wrongAudience},
		{"tampered signature", "Bearer " + tampered},
		{"not a jwt", "Bearer some.jwt.token"},
		{"wrong scheme", "Basic dXNlcjpwYXNz"},
		{"empty bearer", "Bearer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := doServe(t, n, http.MethodPost, "/mcp/srv-1",
				`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
				http.Header{"Authorization": []string{tc.header}})
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401 (body=%s)", w.Code, w.Body.String())
			}
			if got := w.Header().Get("WWW-Authenticate"); got != "Bearer" {
				t.Fatalf("WWW-Authenticate = %q", got)
			}
		})
	}
}

// TestServeKeycloakModeWithoutTokenUsesTheModeDefault pins the identity a
// token-less request runs as: the development identity locally, and the
// role-less anonymous identity in production. Both match the Node Gateway.
func TestServeKeycloakModeWithoutTokenUsesTheModeDefault(t *testing.T) {
	t.Parallel()
	h := newJWKSHarness(t)
	n := newTestNode(t, h.configure)
	downstream := newFakeDownstream(t)
	registerServer(t, n, "srv-1", downstream, true)

	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`
	w := doServe(t, n, http.MethodPost, "/mcp/srv-1", body, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	if !downstreamSawSubject(t, downstream, "dev-user") {
		t.Fatalf("non-production anonymous must be the development identity: %+v", downstream.seen())
	}

	production := newTestNode(t, func(c *config.Config) {
		h.configure(c)
		c.Production = true
	})
	productionDownstream := newFakeDownstream(t)
	registerServer(t, production, "srv-1", productionDownstream, true)

	w = doServe(t, production, http.MethodPost, "/mcp/srv-1", body, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	if !downstreamSawSubject(t, productionDownstream, "anonymous") {
		t.Fatalf("production anonymous identity expected: %+v", productionDownstream.seen())
	}
}

// TestServeModeNoneIgnoresBearer pins AUTH_MODE=none: any Authorization header
// is ignored rather than validated, so a stale token cannot lock a caller out of
// a deployment with no verifier, and the request runs as the intranet identity.
func TestServeModeNoneIgnoresBearer(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, func(c *config.Config) {
		c.AuthMode = "none"
		c.DevAuth = false
		c.AnonymousSubject = "intranet-caller"
		c.AnonymousRoles = []string{"mcp-admin"}
	})
	downstream := newFakeDownstream(t)
	registerServer(t, n, "srv-1", downstream, true)

	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`
	for _, header := range []http.Header{
		nil,
		{"Authorization": []string{"Bearer stale-token"}},
		{"Authorization": []string{"Basic dXNlcjpwYXNz"}},
	} {
		w := doServe(t, n, http.MethodPost, "/mcp/srv-1", body, header)
		if w.Code != http.StatusOK {
			t.Fatalf("header %v: status = %d body=%s", header, w.Code, w.Body.String())
		}
	}
	if !downstreamSawSubject(t, downstream, "intranet-caller") {
		t.Fatalf("intranet identity expected: %+v", downstream.seen())
	}
}

func TestServeGoodCrewTokenFromMCPBody(t *testing.T) {
	t.Parallel()
	h := newJWKSHarness(t)
	n := newTestNode(t, h.configure)
	downstream := newFakeDownstream(t)
	registerServer(t, n, "srv-1", downstream, true)

	// No Authorization header: the GoodCrew token rides in params._meta.token
	// and must authenticate the request.
	token := h.token(t, map[string]any{"preferred_username": "goodcrew-agent"})
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{` +
		`"name":"echo","_meta":{"token":"` + token + `"}}}`
	w := doServe(t, n, http.MethodPost, "/mcp/srv-1", body, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	if !downstreamSawSubject(t, downstream, "user-1") {
		t.Fatalf("body token did not authenticate the request: %+v", downstream.seen())
	}
	if !downstreamSawUsername(t, downstream, "goodcrew-agent") {
		t.Fatalf("body token claims were not mapped: %+v", downstream.seen())
	}

	// A header that disagrees with the body token is a conflict, not a
	// preference: verifying only one of two credentials would let a caller pick
	// which one is checked.
	conflicting := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{` +
		`"name":"echo","_meta":{"token":"` + h.token(t, map[string]any{"sub": "other"}) + `"}}}`
	w = doServe(t, n, http.MethodPost, "/mcp/srv-1", conflicting,
		http.Header{"Authorization": []string{"Bearer " + token}})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("conflicting tokens status = %d, want 401", w.Code)
	}

	// Two different GoodCrew tokens in one batch are rejected outright, exactly
	// as the Node Gateway throws for them.
	batch := `[{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"_meta":{"token":"` + token + `"}}},` +
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"_meta":{"token":"second-token"}}}]`
	w = doServe(t, n, http.MethodPost, "/mcp/srv-1", batch, nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("conflicting batch tokens status = %d, want 401", w.Code)
	}
}

// downstreamSawSubject reports whether the downstream received a request whose
// injected user context carries the given subject.
func downstreamSawSubject(t *testing.T, downstream *fakeDownstream, subject string) bool {
	t.Helper()
	return downstreamSawUserField(t, downstream, "subject", subject)
}

func downstreamSawUsername(t *testing.T, downstream *fakeDownstream, username string) bool {
	t.Helper()
	return downstreamSawUserField(t, downstream, "username", username)
}

func downstreamSawUserField(t *testing.T, downstream *fakeDownstream, field, want string) bool {
	t.Helper()
	for _, req := range downstream.seen() {
		meta, _ := req.Params["_meta"].(map[string]any)
		userCtx, _ := meta["com.mcp-platform/user-context"].(map[string]any)
		if userCtx[field] == want {
			return true
		}
	}
	return false
}
