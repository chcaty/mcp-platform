package node

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/config"
	"github.com/mcp-platform/gateway/internal/registry"
)

// --- routing ---------------------------------------------------------------

func TestServeMCPRequiresPostAndKnownServer(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)

	// Unknown server id.
	w := doServe(t, n, http.MethodPost, "/mcp/missing",
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown server = %d, want 404", w.Code)
	}

	// Known but not connected: the reload error is expected (dead URL), the
	// registry still records the server in its error state.
	_ = n.reg.Reload(context.Background(), "down", registry.RouteConfig{
		URL: "http://127.0.0.1:1", Transport: "http", Expose: true, Enabled: true,
	})
	setDocument(n, allAccess())
	w = doServe(t, n, http.MethodPost, "/mcp/down",
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("disconnected server = %d, want 503", w.Code)
	}
	if got := w.Header().Get("Retry-After"); got != "1" {
		t.Fatalf("Retry-After = %q, want 1", got)
	}

	// Non-POST on a healthy server.
	registerServer(t, n, "srv-1", downstream, true)
	w = doServe(t, n, http.MethodGet, "/mcp/srv-1", "", nil)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp = %d, want 405", w.Code)
	}
}

func TestServeHostRouting(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, func(c *config.Config) {
		c.HostRoutes = map[string]string{"tools.example.com": "srv-1"}
	})
	downstream := newFakeDownstream(t)
	registerServer(t, n, "srv-1", downstream, true)

	// Second server with a distinguishable tool, to prove the Host mapping
	// narrows the dispatch to srv-1 instead of aggregating everything.
	other := newFakeDownstream(t)
	other.mu.Lock()
	other.tools = []map[string]any{{"name": "sing", "description": "Sings", "inputSchema": map[string]any{}}}
	other.mu.Unlock()
	if err := n.reg.Reload(context.Background(), "srv-2", registry.RouteConfig{
		URL: other.srv.URL, Transport: "http", Expose: true, Enabled: true,
	}); err != nil {
		t.Fatalf("Reload srv-2: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "http://tools.example.com/mcp",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	w := httptest.NewRecorder()
	n.handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("host-routed request = %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "echo") || strings.Contains(w.Body.String(), "sing") {
		t.Fatalf("host routing did not narrow to srv-1: %s", w.Body.String())
	}

	// An unmapped host falls back to the aggregate /mcp view (both servers).
	req = httptest.NewRequest(http.MethodPost, "http://unknown.example.com/mcp",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	w = httptest.NewRecorder()
	n.handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("unknown host = %d, want 200 (aggregate view)", w.Code)
	}
	if !strings.Contains(w.Body.String(), "echo") || !strings.Contains(w.Body.String(), "sing") {
		t.Fatalf("aggregate view missing tools: %s", w.Body.String())
	}
}

func TestServePublicationRouting(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	registerServer(t, n, "srv-1", downstream, true)

	n.mu.Lock()
	n.document.Publications = map[string]contracts.RouteToolPublication{
		"pub-ok": testPublication(t, n, "srv-1", "echo", "echo"),
		"pub-bad": {
			DisplayName: "Broken", Revision: 1,
			Tools: []contracts.ToolPublicationBinding{{
				ExposedName: "x", SourceServerID: "gone", SourceToolName: "x",
			}},
		},
	}
	n.mu.Unlock()

	// Unknown publication.
	w := doServe(t, n, http.MethodPost, "/mcp/publish/missing",
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown publication = %d, want 404", w.Code)
	}

	// Publication whose source server is not connected -> 503 + Retry-After.
	w = doServe(t, n, http.MethodPost, "/mcp/publish/pub-bad",
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("not-ready publication = %d, want 503", w.Code)
	}
	if got := w.Header().Get("Retry-After"); got != "1" {
		t.Fatalf("Retry-After = %q", got)
	}

	// Healthy publication is served.
	w = doServe(t, n, http.MethodPost, "/mcp/publish/pub-ok",
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("healthy publication = %d %s", w.Code, w.Body.String())
	}

	// The selected tool is forwarded through the publication binding.
	w = doServe(t, n, http.MethodPost, "/mcp/publish/pub-ok",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("tools/call via publication = %d %s", w.Code, w.Body.String())
	}
}

// --- rate limiting / manager bypass ---------------------------------------

func TestServeRateLimit(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, func(c *config.Config) {
		c.RateLimitEnabled = true
		c.RateLimitWindow = time.Minute
		c.RateLimitMaxReqs = 1
	})
	downstream := newFakeDownstream(t)
	registerServer(t, n, "srv-1", downstream, true)

	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	w := doServe(t, n, http.MethodPost, "/mcp/srv-1", body, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("first request = %d, want 200", w.Code)
	}
	w = doServe(t, n, http.MethodPost, "/mcp/srv-1", body, nil)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("second request = %d, want 429", w.Code)
	}
	if decodeJSON(t, w)["error"] != "Rate limit exceeded" {
		t.Fatalf("429 body = %s", w.Body.String())
	}
}

func TestServeManagerTokenBypassesAuthAndRateLimit(t *testing.T) {
	t.Parallel()
	h := newJWKSHarness(t)
	n := newTestNode(t, func(c *config.Config) {
		h.configure(c)
		c.ManagerToken = "mgr-secret"
		c.RateLimitEnabled = true
		c.RateLimitWindow = time.Minute
		c.RateLimitMaxReqs = 1 // would reject the second call
	})
	downstream := newFakeDownstream(t)
	registerServer(t, n, "srv-1", downstream, true)

	// The Manager credential is not a user identity: it is recognized before
	// verification and is exempt from the caller rate limit.
	header := http.Header{"Authorization": []string{"Bearer mgr-secret"}}
	for i := 0; i < 3; i++ {
		w := doServe(t, n, http.MethodPost, "/mcp/srv-1",
			`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, header)
		if w.Code != http.StatusOK {
			t.Fatalf("manager request %d = %d %s", i, w.Code, w.Body.String())
		}
	}

	// Any other token is a user credential and IS rate limited, whichever
	// identity it verifies to.
	user := http.Header{"Authorization": []string{"Bearer " + h.token(t, nil)}}
	w := doServe(t, n, http.MethodPost, "/mcp/srv-1",
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, user)
	if w.Code != http.StatusOK {
		t.Fatalf("user first call = %d, want 200", w.Code)
	}
	w = doServe(t, n, http.MethodPost, "/mcp/srv-1",
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, user)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("user second call = %d, want 429", w.Code)
	}

	// A wrong manager token falls through to normal authentication, which
	// rejects it: a presented credential is never silently ignored.
	w = doServe(t, n, http.MethodPost, "/mcp/srv-1",
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		http.Header{"Authorization": []string{"Bearer wrong"}})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token = %d, want 401", w.Code)
	}
}

// --- MCP through the node --------------------------------------------------

func TestServeMCPToolCallThroughNode(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	registerServer(t, n, "srv-1", downstream, true)

	w := doServe(t, n, http.MethodPost, "/mcp/srv-1",
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"echo"}}`,
		http.Header{"X-Request-ID": []string{"req-9"}})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d %s", w.Code, w.Body.String())
	}
	env := decodeJSON(t, w)
	if env["jsonrpc"] != "2.0" || env["id"].(float64) != 9 {
		t.Fatalf("envelope = %s", w.Body.String())
	}
	result := env["result"].(map[string]any)
	if result["content"] == nil {
		t.Fatalf("result = %#v", result)
	}

	// The downstream must have seen the request-id from the header.
	var meta map[string]any
	for _, req := range downstream.seen() {
		if req.Method == "tools/call" {
			meta, _ = req.Params["_meta"].(map[string]any)
		}
	}
	if meta == nil || meta["com.mcp-platform/request-id"] != "req-9" {
		t.Fatalf("request-id not forwarded: %#v", meta)
	}
}
