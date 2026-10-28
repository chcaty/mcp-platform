package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

// TestPinnedHeadersNotSecretResolved pins a divergence from the TypeScript
// TestDownstreamCredentialsAreResolvedAndApplied covers the credential chain the
// data plane used to drop: a `secret:`-prefixed static header is resolved to the
// real value, and `authentication` — the field that actually carries a downstream
// bearer token or API key — is applied.
//
// Node resolves this in downstreamHeaders() for every connection and every raw
// request (the removed apps/gateway/src/registry.ts:230,402). The Go registry sent
// config.Headers verbatim and RouteConfig had no Authentication field, so a
// protected downstream answered 401 no matter what the Console stored.
func TestDownstreamCredentialsAreResolvedAndApplied(t *testing.T) {
	t.Setenv("TEST_DOWNSTREAM_TOKEN", "resolved-secret")

	config := RouteConfig{
		URL:       "",
		Transport: "http",
		Enabled:   true,
		Headers: map[string]string{
			"X-Static": "plain",
			// Header values are literal unless they carry the `secret:` prefix,
			// which then names the secret — `env:NAME`, `file:PATH`, a bare path
			// or a plain name (downstream-auth.ts).
			"X-Literal":  "env:TEST_DOWNSTREAM_TOKEN",
			"X-Prefixed": "secret:env:TEST_DOWNSTREAM_TOKEN",
		},
		Authentication: &contracts.DownstreamAuthentication{
			Type: "bearer", SecretRef: "env:TEST_DOWNSTREAM_TOKEN",
		},
	}

	fake := newFakeMCP(t)
	config.URL = fake.srv.URL
	r := New()
	if err := r.Reload(context.Background(), "srv", config); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	// Every request the Gateway makes must carry the credential: the handshake,
	// capability discovery, and a proxied tool call.
	if _, err := r.RawRequest(context.Background(), "srv", "", "tools/call",
		map[string]any{"name": "echo"}, 7); err != nil {
		t.Fatalf("RawRequest: %v", err)
	}

	requests := fake.requests()
	if len(requests) < 3 {
		t.Fatalf("expected initialize, discovery and the raw request, got %d", len(requests))
	}
	for _, req := range requests {
		if got := req.Headers.Get("Authorization"); got != "Bearer resolved-secret" {
			t.Errorf("%s: Authorization = %q, want the resolved bearer", req.Method, got)
		}
		if got := req.Headers.Get("X-Static"); got != "plain" {
			t.Errorf("%s: X-Static = %q", req.Method, got)
		}
		if got := req.Headers.Get("X-Literal"); got != "env:TEST_DOWNSTREAM_TOKEN" {
			t.Errorf("%s: X-Literal = %q, want the verbatim value", req.Method, got)
		}
		if got := req.Headers.Get("X-Prefixed"); got != "resolved-secret" {
			t.Errorf("%s: X-Prefixed = %q, want the resolved secret", req.Method, got)
		}
	}
}

// TestDownstreamCredentialsApiKey covers the second authentication type: it
// writes the secret into its own header rather than Authorization.
func TestDownstreamCredentialsApiKey(t *testing.T) {
	t.Setenv("TEST_DOWNSTREAM_API_KEY", "key-value")

	fake := newFakeMCP(t)
	r := New()
	if err := r.Reload(context.Background(), "srv", RouteConfig{
		URL:       fake.srv.URL,
		Transport: "http",
		Enabled:   true,
		Authentication: &contracts.DownstreamAuthentication{
			Type: "api-key", SecretRef: "env:TEST_DOWNSTREAM_API_KEY", Header: "X-API-Key",
		},
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	inits := fake.requestsFor("initialize")
	if len(inits) == 0 {
		t.Fatal("initialize not received")
	}
	if got := inits[0].Headers.Get("X-API-Key"); got != "key-value" {
		t.Fatalf("X-API-Key = %q, want key-value", got)
	}
	if got := inits[0].Headers.Get("Authorization"); got != "" {
		t.Fatalf("api-key must not set Authorization, got %q", got)
	}
}

// TestUnresolvableDownstreamCredentialFailsTheConnection pins that a broken
// credential reference is a connection error rather than a request sent without
// its credential: the latter turns a configuration mistake into a downstream 401
// that looks like a permission problem.
func TestUnresolvableDownstreamCredentialFailsTheConnection(t *testing.T) {
	fake := newFakeMCP(t)
	r := New()
	err := r.Reload(context.Background(), "srv", RouteConfig{
		URL:       fake.srv.URL,
		Transport: "http",
		Enabled:   true,
		Authentication: &contracts.DownstreamAuthentication{
			Type: "bearer", SecretRef: "env:TEST_DOWNSTREAM_ABSENT_CREDENTIAL",
		},
	})
	if err == nil {
		t.Fatal("an unresolvable credential must fail the connection")
	}
	if !strings.Contains(err.Error(), "TEST_DOWNSTREAM_ABSENT_CREDENTIAL") {
		t.Fatalf("error = %v, want it to name the missing variable", err)
	}
	if len(fake.requestsFor("initialize")) != 0 {
		t.Fatal("no request may reach the downstream without its credential")
	}
}
