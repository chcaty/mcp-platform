package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// --- initialize ------------------------------------------------------------

func TestServeMCPInitializeNegotiatesProtocolVersion(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	h, _ := newHarness(t, downstream, allAccess)

	code, env := doServe(t, h, "initialize",
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		testUser(), "req-1", "srv-1")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	assertEnvelope(t, env, 1)

	result, ok := env["result"].(map[string]any)
	if !ok {
		t.Fatalf("result = %#v", env["result"])
	}
	// The gateway pins the negotiated protocol version to 2025-03-26.
	if result["protocolVersion"] != "2025-03-26" {
		t.Fatalf("protocolVersion = %v, want 2025-03-26", result["protocolVersion"])
	}
	caps, ok := result["capabilities"].(map[string]any)
	if !ok {
		t.Fatalf("capabilities = %#v", result["capabilities"])
	}
	for _, capName := range []string{"tools", "resources", "prompts"} {
		if _, ok := caps[capName]; !ok {
			t.Fatalf("capability %q missing: %#v", capName, caps)
		}
	}
	info := result["serverInfo"].(map[string]any)
	if info["name"] != "mcp-platform-gateway" {
		t.Fatalf("serverInfo = %#v", info)
	}

	// The registry offers the newest stateful revision; older peers may negotiate down.
	inits := downstream.seen("initialize")
	if len(inits) != 1 {
		t.Fatalf("downstream initialize calls = %d, want 1", len(inits))
	}
	if inits[0].Params["protocolVersion"] != "2025-11-25" {
		t.Fatalf("downstream saw protocolVersion %v", inits[0].Params["protocolVersion"])
	}
}

func TestServeMCPAdvertisesAppsForVisibleTools(t *testing.T) {
	downstream := newFakeDownstream(t)
	downstream.setTools([]map[string]any{{
		"name": "weather", "inputSchema": map[string]any{"type": "object"},
		"_meta": map[string]any{"ui": map[string]any{"resourceUri": "ui://weather/view.html"}},
	}})
	h, _ := newHarness(t, downstream, allAccess)
	for _, serverID := range []string{"srv-1", ""} {
		_, env := doServe(t, h, "initialize",
			`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
			testUser(), "req-app", serverID)
		result, ok := env["result"].(map[string]any)
		if !ok {
			t.Fatalf("initialize result for %q = %#v", serverID, env)
		}
		caps := result["capabilities"].(map[string]any)
		extensions, ok := caps["extensions"].(map[string]any)
		if !ok || extensions["io.modelcontextprotocol/ui"] == nil {
			t.Fatalf("route %q did not advertise MCP Apps: %#v", serverID, caps)
		}
	}
}

func TestServeMCPConnectsWithCurrentCoreProtocol(t *testing.T) {
	downstream := newFakeDownstream(t)
	h, _ := newHarness(t, downstream, allAccess)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeMCP(w, r, testUser(), "req-current", "srv-1")
	}))
	defer endpoint.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "current-client", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if result := session.InitializeResult(); result == nil || result.ProtocolVersion != "2026-07-28" {
		t.Fatalf("Gateway negotiated %+v, want current core MCP protocol", result)
	}
	if _, err := session.ListTools(ctx, nil); err != nil {
		t.Fatalf("tools/list with current protocol: %v", err)
	}
}

// --- protocol-level errors -------------------------------------------------

func TestServeMCPProtocolErrors(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	h, _ := newHarness(t, downstream, allAccess)

	// Parse error: invalid JSON. The parser cannot recover an id, so it is null.
	_, env := doServe(t, h, "tools/list", `{not json`, testUser(), "r", "srv-1")
	if env["jsonrpc"] != "2.0" {
		t.Fatalf("envelope = %#v", env)
	}
	errObj := env["error"].(map[string]any)
	if int(errObj["code"].(float64)) != -32700 {
		t.Fatalf("parse error = %#v", errObj)
	}

	// Unknown method.
	_, env = doServe(t, h, "bogus/method", `{"jsonrpc":"2.0","id":"x","method":"bogus/method"}`, testUser(), "r", "srv-1")
	assertEnvelope(t, env, "x")
	errObj = env["error"].(map[string]any)
	if int(errObj["code"].(float64)) != -32601 {
		t.Fatalf("method-not-found error = %#v", errObj)
	}

	// notifications/initialized is acknowledged with 202 and no body.
	req := httptest.NewRequest(http.MethodPost, "/mcp/srv-1",
		strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	w := httptest.NewRecorder()
	h.ServeMCP(w, req, testUser(), "r", "srv-1")
	if w.Code != http.StatusAccepted {
		t.Fatalf("notifications/initialized status = %d, want 202", w.Code)
	}
}

// TestServeMCPPing pins the base-protocol utility method. The Node Gateway gets
// it from the MCP SDK's server; Go answered -32601, so every liveness probe that
// goes through the Gateway — including the Manager's own
// POST /api/servers/:id/check — reported the service as unreachable.
func TestServeMCPPing(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	h, _ := newHarness(t, downstream, allAccess)

	code, env := doServe(t, h, "", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, testUser(), "r", "srv-1")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if env["error"] != nil {
		t.Fatalf("ping must be answered locally: %#v", env)
	}
	if _, ok := env["result"].(map[string]any); !ok {
		t.Fatalf("ping result = %#v, want an object", env["result"])
	}
	// The probe is answered by the Gateway: it must not be forwarded to the
	// downstream server, whose own ping has nothing to do with the route.
	for _, call := range downstream.seen("ping") {
		t.Fatalf("ping must not be forwarded downstream: %+v", call)
	}
}
