package registry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/mcpapps"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDownstreamProbeDoesNotForwardCredentialsOnRedirect(t *testing.T) {
	var reached atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Store(true)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	registry := New()
	defer registry.CloseAll()
	_ = registry.Reload(t.Context(), "redirect", RouteConfig{
		URL: source.URL, Enabled: true, Headers: map[string]string{"Authorization": "Bearer downstream-secret"},
	})
	if reached.Load() {
		t.Fatal("downstream credentials were sent to a redirected endpoint")
	}
}

func TestReloadPrefersCurrentProtocolForModernDownstream(t *testing.T) {
	uri := "ui://weather/view.html?build=3"
	server := mcp.NewServer(&mcp.Implementation{Name: "modern-app", Version: "1"}, nil)
	if err := mcpapps.AddTool(server, &mcp.Tool{Name: "weather", InputSchema: map[string]any{"type": "object"},
		Meta: mcp.Meta{"ui": map[string]any{"resourceUri": uri}}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{}, nil
		}); err != nil {
		t.Fatal(err)
	}
	if err := mcpapps.AddResource(server, &mcp.Resource{Name: "Weather", URI: uri},
		func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
				URI: uri, MIMEType: mcpapps.ResourceMIMEType, Text: "<!doctype html><html></html>",
			}}}, nil
		}); err != nil {
		t.Fatal(err)
	}
	server.AddPrompt(&mcp.Prompt{Name: "hint"}, func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return &mcp.GetPromptResult{}, nil
	})
	httpServer := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}))
	defer httpServer.Close()
	registry := New()
	if err := registry.Reload(t.Context(), "modern", RouteConfig{
		URL: httpServer.URL, Transport: "http", Enabled: true, Expose: true,
	}); err != nil {
		t.Fatal(err)
	}
	snapshot := registry.Get("modern")
	if snapshot == nil || snapshot.Protocol == nil || snapshot.Protocol.NegotiatedVersion != modernProtocolVersion {
		t.Fatalf("modern protocol discovery = %+v", snapshot)
	}
	if len(snapshot.Tools) != 1 || len(snapshot.Resources) != 1 || len(snapshot.Prompts) != 1 {
		t.Fatalf("modern capability lists = %+v", snapshot)
	}
	result, err := registry.RawRequest(t.Context(), "modern", "", "resources/read", map[string]any{"uri": uri}, 14)
	if err != nil {
		t.Fatal(err)
	}
	contents, _ := result.(map[string]any)["contents"].([]any)
	if len(contents) != 1 || contents[0].(map[string]any)["uri"] != uri {
		t.Fatalf("modern UI resource read = %+v", result)
	}
}

// --- Reload / lifecycle ---------------------------------------------------

func TestReloadSingleURLConnectsAndDiscovers(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	r := New()

	err := r.Reload(context.Background(), "srv", RouteConfig{
		DisplayName: "Test",
		URL:         fake.srv.URL,
		Transport:   "http",
		Expose:      true,
		Headers:     map[string]string{"X-Custom": "v1"},
		Enabled:     true,
	})
	if err != nil {
		t.Fatalf("Reload: %v", err)
	}

	snap := r.Get("srv")
	if snap == nil {
		t.Fatal("Get returned nil after Reload")
	}
	if snap.Status != StatusConnected {
		t.Fatalf("status = %s, want connected (error=%q)", snap.Status, snap.Error)
	}
	if len(snap.Tools) != 2 || snap.Tools[0].Name != "echo" {
		t.Fatalf("tools not discovered: %+v", snap.Tools)
	}
	if snap.Tools[0].Description != "Echo back" {
		t.Fatalf("tool description lost: %+v", snap.Tools[0])
	}
	if snap.Tools[0].InputSchema["type"] != "object" {
		t.Fatalf("inputSchema lost: %+v", snap.Tools[0].InputSchema)
	}
	if snap.Tools[0].Meta["x"] != "y" {
		t.Fatalf("_meta lost: %+v", snap.Tools[0].Meta)
	}
	if len(snap.Resources) != 1 || snap.Resources[0].URI != "res://one" ||
		snap.Resources[0].MimeType != "text/plain" {
		t.Fatalf("resources not discovered: %+v", snap.Resources)
	}
	if len(snap.Prompts) != 1 || snap.Prompts[0].Name != "greet" {
		t.Fatalf("prompts not discovered: %+v", snap.Prompts)
	}

	// The handshake must negotiate the pinned protocol version.
	inits := fake.requestsFor("initialize")
	if len(inits) != 1 {
		t.Fatalf("initialize calls = %d, want 1", len(inits))
	}
	if got := inits[0].Params["protocolVersion"]; got != legacyProtocolVersion {
		t.Fatalf("initialize protocolVersion = %v, want %s", got, legacyProtocolVersion)
	}
	if got := fake.protocolVersion(); got != legacyProtocolVersion {
		t.Fatalf("downstream saw protocolVersion %q", got)
	}
	if len(fake.requestsFor("notifications/initialized")) != 1 {
		t.Fatal("initialized notification not sent")
	}

	// Configured headers ride on every downstream request.
	if got := inits[0].Headers.Get("X-Custom"); got != "v1" {
		t.Fatalf("custom header not forwarded: %q", got)
	}
	if got := inits[0].Headers.Get("Content-Type"); got != "application/json" {
		t.Fatalf("content-type = %q", got)
	}
	if got := inits[0].Headers.Get("Accept"); !strings.Contains(got, "text/event-stream") {
		t.Fatalf("accept = %q, want event-stream support", got)
	}
}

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

func TestReloadDisabled(t *testing.T) {
	t.Parallel()
	r := New()
	if err := r.Reload(context.Background(), "srv", RouteConfig{Enabled: false}); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	snap := r.Get("srv")
	if snap.Status != StatusDisabled {
		t.Fatalf("status = %s, want disabled", snap.Status)
	}
	if got := r.ClientFor("srv", ""); got != nil {
		t.Fatal("disabled server must have no client")
	}
	if got := r.RoutablePods("srv"); len(got) != 0 {
		t.Fatalf("disabled server must have no routable pods: %+v", got)
	}
	if got := r.SelectPod("srv"); got != "" {
		t.Fatalf("SelectPod = %q, want empty", got)
	}
}

func TestReloadNoAddress(t *testing.T) {
	t.Parallel()
	r := New()
	if err := r.Reload(context.Background(), "srv", RouteConfig{Enabled: true}); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	snap := r.Get("srv")
	if snap.Status != StatusError || snap.Error != "no address configured" {
		t.Fatalf("status = %s (%q), want error/no address configured", snap.Status, snap.Error)
	}
}

func TestReloadUnreachableSingleURL(t *testing.T) {
	t.Parallel()
	r := New()
	// Port 1 on loopback is never listening; connection is refused instantly.
	err := r.Reload(context.Background(), "srv", RouteConfig{
		URL:       "http://127.0.0.1:1",
		Transport: "http",
		Enabled:   true,
	})
	if err == nil {
		t.Fatal("Reload must return the connection error for a single-URL server")
	}
	snap := r.Get("srv")
	if snap.Status != StatusError || snap.Error != "all replicas unreachable" {
		t.Fatalf("status = %s (%q), want error/all replicas unreachable", snap.Status, snap.Error)
	}
}

func TestReloadPodsAggregateStatus(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	r := New()

	err := r.Reload(context.Background(), "srv", RouteConfig{
		Transport: "http",
		Enabled:   true,
		Pods: []contracts.RoutePodEntry{
			{PodID: "up", URL: fake.srv.URL},
			{PodID: "down", URL: "http://127.0.0.1:1"},
		},
	})
	// Pinned: for multi-pod servers the per-pod connection error is only
	// logged (registry.go:172-176), never returned.
	if err != nil {
		t.Fatalf("Reload must not fail on one bad pod, got %v", err)
	}

	snap := r.Get("srv")
	if snap.Status != StatusConnected {
		t.Fatalf("status = %s, want connected while one pod is healthy", snap.Status)
	}
	routable := r.RoutablePods("srv")
	if len(routable) != 1 || routable[0].PodID != "up" {
		t.Fatalf("RoutablePods = %+v, want only the healthy pod", routable)
	}

	if got := r.ClientFor("srv", "up"); got == nil {
		t.Fatal("ClientFor(up) must return a client")
	}
	// Pinned: ClientFor returns the client even for a connection whose
	// initialize failed — status is advisory only (registry.go:433-448).
	if got := r.ClientFor("srv", "down"); got == nil {
		t.Fatal("pinned: ClientFor(down) still returns the errored pod's client")
	}

	// All pods down -> aggregate error.
	r2 := New()
	if err := r2.Reload(context.Background(), "srv", RouteConfig{
		Transport: "http",
		Enabled:   true,
		Pods: []contracts.RoutePodEntry{
			{PodID: "p1", URL: "http://127.0.0.1:1"},
			{PodID: "p2", URL: "http://127.0.0.1:1"},
		},
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if snap := r2.Get("srv"); snap.Status != StatusError || snap.Error != "all replicas unreachable" {
		t.Fatalf("status = %s (%q), want all replicas unreachable", snap.Status, snap.Error)
	}
}

func TestReloadResetsCapabilities(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	r := New()
	cfg := RouteConfig{URL: fake.srv.URL, Transport: "http", Expose: true, Enabled: true}
	if err := r.Reload(context.Background(), "srv", cfg); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if len(r.Get("srv").Tools) == 0 {
		t.Fatal("tools missing after first reload")
	}

	// Second reload against a server that lists no tools.
	fake.setLists(nil, nil, nil)
	if err := r.Reload(context.Background(), "srv", cfg); err != nil {
		t.Fatalf("Reload 2: %v", err)
	}
	snap := r.Get("srv")
	if len(snap.Tools) != 0 || len(snap.Resources) != 0 || len(snap.Prompts) != 0 {
		t.Fatalf("capabilities must be reset on reload: %+v", snap)
	}
}

func TestGetListRemoveCloseAll(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	r := New()
	if err := r.Reload(context.Background(), "a", RouteConfig{URL: fake.srv.URL, Transport: "http", Enabled: true}); err != nil {
		t.Fatalf("Reload a: %v", err)
	}
	if err := r.Reload(context.Background(), "b", RouteConfig{URL: fake.srv.URL, Transport: "http", Enabled: true}); err != nil {
		t.Fatalf("Reload b: %v", err)
	}

	if got := r.List(); len(got) != 2 {
		t.Fatalf("List = %d entries, want 2", len(got))
	}
	if got := r.Get("missing"); got != nil {
		t.Fatalf("Get(missing) = %+v, want nil", got)
	}

	r.Remove("a")
	if got := r.Get("a"); got != nil {
		t.Fatalf("Get after Remove = %+v, want nil", got)
	}
	if got := r.List(); len(got) != 1 {
		t.Fatalf("List after Remove = %d, want 1", len(got))
	}

	r.CloseAll()
	if got := r.List(); len(got) != 0 {
		t.Fatalf("List after CloseAll = %d, want 0", len(got))
	}
}
