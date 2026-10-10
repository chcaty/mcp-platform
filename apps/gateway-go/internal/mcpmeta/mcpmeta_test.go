package mcpmeta

import (
	"encoding/json"
	"testing"

	"github.com/mcp-platform/contracts"
)

// TestDownstreamParamsInjectsIdentityOverTheClientsMeta pins the shape the
// downstream sees: the client's own `_meta` entries survive, the reserved keys are
// the platform's, and the caller's map is not modified.
func TestDownstreamParamsInjectsIdentityOverTheClientsMeta(t *testing.T) {
	t.Parallel()
	user := &contracts.UserContext{
		Subject: "alice", Username: "alice",
		Groups: []string{"devs"}, Roles: []string{"editor"},
		Issuer: "https://issuer", Audience: []string{"mcp"},
	}
	params := map[string]any{
		"name": "echo",
		"_meta": map[string]any{
			"progressToken": "client-token",
			// A client must not be able to speak as the platform:
			UserContextKey: map[string]any{"subject": "mallory"},
			RequestIDKey:   "client-request-id",
		},
	}

	downstream := DownstreamParams(params, user, "req-1")

	meta, ok := downstream["_meta"].(map[string]any)
	if !ok {
		t.Fatalf("_meta = %#v", downstream["_meta"])
	}
	if meta["progressToken"] != "client-token" {
		t.Errorf("the client's own _meta entry was dropped: %#v", meta)
	}
	if meta[RequestIDKey] != "req-1" {
		t.Errorf("%s = %v, want the platform request id", RequestIDKey, meta[RequestIDKey])
	}
	identity, ok := meta[UserContextKey].(contracts.UserContext)
	if !ok {
		t.Fatalf("%s = %#v, want the resolved user", UserContextKey, meta[UserContextKey])
	}
	if identity.Subject != "alice" || identity.Issuer != "https://issuer" {
		t.Errorf("identity = %+v, want the authenticated caller", identity)
	}
	if downstream["name"] != "echo" {
		t.Errorf("name = %v, want the original parameter", downstream["name"])
	}

	// The caller's map is untouched (the Node helper copies too).
	original := params["_meta"].(map[string]any)
	if original[RequestIDKey] != "client-request-id" {
		t.Errorf("DownstreamParams modified the caller's _meta: %#v", original)
	}
}

// TestDownstreamParamsDropsRawTokenClaims is the security half: the downstream
// needs the mapped identity, not the credential's payload. The Node Gateway sends
// `{...user, claims: {}}`; forwarding the raw claims instead leaks the token
// contents to every downstream MCP.
func TestDownstreamParamsDropsRawTokenClaims(t *testing.T) {
	t.Parallel()
	user := &contracts.UserContext{
		Subject: "alice", Issuer: "https://issuer",
		Claims: map[string]any{"scope": "openid", "sid": "session-1"},
	}

	downstream := DownstreamParams(map[string]any{}, user, "req-1")
	meta := downstream["_meta"].(map[string]any)
	identity := meta[UserContextKey].(contracts.UserContext)

	if len(identity.Claims) != 0 {
		t.Fatalf("claims = %#v, want them dropped", identity.Claims)
	}
	encoded, err := json.Marshal(identity)
	if err != nil {
		t.Fatalf("marshal identity: %v", err)
	}
	if string(encoded) != `{"subject":"alice","groups":null,"roles":null,"issuer":"https://issuer","audience":null}` {
		t.Fatalf("identity JSON = %s, want the claims-free mapping", encoded)
	}

	// And the caller's user object is not modified.
	if len(user.Claims) != 2 {
		t.Fatalf("DownstreamParams cleared the caller's claims: %#v", user.Claims)
	}
}

// TestDownstreamParamsCreatesMetaWhenTheClientSentNone covers the other branch:
// most calls carry no `_meta` at all.
func TestDownstreamParamsCreatesMetaWhenTheClientSentNone(t *testing.T) {
	t.Parallel()
	user := &contracts.UserContext{Subject: "alice", Issuer: "https://issuer"}

	downstream := DownstreamParams(map[string]any{"name": "echo"}, user, "req-2")
	meta, ok := downstream["_meta"].(map[string]any)
	if !ok {
		t.Fatalf("_meta = %#v, want one to be created", downstream["_meta"])
	}
	if _, ok := meta[UserContextKey]; !ok {
		t.Errorf("identity missing from _meta: %#v", meta)
	}
	if meta[RequestIDKey] != "req-2" {
		t.Errorf("%s = %v", RequestIDKey, meta[RequestIDKey])
	}
}
