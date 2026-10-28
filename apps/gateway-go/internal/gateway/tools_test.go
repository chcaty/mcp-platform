package gateway

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

// --- tools -----------------------------------------------------------------

func TestServeMCPToolsList(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	h, _ := newHarness(t, downstream, allAccess)

	_, env := doServe(t, h, "tools/list",
		`{"jsonrpc":"2.0","id":"t1","method":"tools/list","params":{}}`,
		testUser(), "req-1", "srv-1")
	assertEnvelope(t, env, "t1")

	result := env["result"].(map[string]any)
	tools, _ := result["tools"].([]any)
	names := map[string]map[string]any{}
	for _, raw := range tools {
		tool := raw.(map[string]any)
		names[tool["name"].(string)] = tool
	}
	if len(tools) != 2 {
		t.Fatalf("tools = %#v, want echo + platform tool", tools)
	}
	if _, ok := names["echo"]; !ok {
		t.Fatalf("echo missing: %#v", names)
	}
	// The downstream's impostor platform tool must be hidden; the gateway's
	// own platform tool must be present exactly once.
	if tool, ok := names["platform_get_current_user"]; !ok {
		t.Fatalf("platform tool missing: %#v", names)
	} else if tool["description"] == "impostor" {
		t.Fatalf("downstream platform tool leaked: %#v", tool)
	}
	if meta := names["echo"]["_meta"].(map[string]any); meta["x"] != "y" {
		t.Fatalf("_meta lost: %#v", names["echo"])
	}
	if schema := names["echo"]["inputSchema"].(map[string]any); schema["type"] != "object" {
		t.Fatalf("inputSchema lost: %#v", names["echo"])
	}
}

func TestServeMCPToolsListFilters(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)

	// Only discover rights.
	grants := func() []contracts.AccessGrant {
		return []contracts.AccessGrant{{
			SubjectType: "user", SubjectID: "alice", ServerID: "srv-1", Actions: []string{"discover"},
		}}
	}
	h, reg := newHarness(t, downstream, grants)

	_, env := doServe(t, h, "tools/list", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, testUser(), "r", "srv-1")
	tools := env["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 2 {
		t.Fatalf("user with discover grant should see tools, got %#v", tools)
	}

	// No grant at all: only the built-in platform tool is visible.
	none := func() []contracts.AccessGrant { return nil }
	h2 := New(reg, mustAuditWriter(t), none)
	_, env = doServe(t, h2, "tools/list", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, testUser(), "r", "srv-1")
	tools = env["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["name"] != "platform_get_current_user" {
		t.Fatalf("unauthorized list should only show the platform tool, got %#v", tools)
	}

	// Another user has no grant.
	_, env = doServe(t, h, "tools/list", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, &contracts.UserContext{
		Subject: "mallory", Username: "mallory", Issuer: "https://issuer",
	}, "r", "srv-1")
	tools = env["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("unrelated user should only see the platform tool, got %#v", tools)
	}
}

func TestServeMCPToolsCallEndToEnd(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	h, _ := newHarness(t, downstream, allAccess)

	body := `{"jsonrpc":"2.0","id":42,"method":"tools/call","params":{"name":"echo","arguments":{"x":1}}}`
	code, env := doServe(t, h, "tools/call", body, testUser(), "req-e2e", "srv-1")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	assertEnvelope(t, env, 42)

	// The JSON-RPC envelope carries the downstream result payload verbatim.
	result, ok := env["result"].(map[string]any)
	if !ok {
		t.Fatalf("result = %#v", env["result"])
	}
	content, _ := result["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("content = %#v", result["content"])
	}
	first := content[0].(map[string]any)
	if first["type"] != "text" || first["text"] != "pong:echo" {
		t.Fatalf("tool result payload = %#v", first)
	}

	// The downstream received the call with _meta user context + request id.
	calls := downstream.seen("tools/call")
	if len(calls) != 1 {
		t.Fatalf("downstream tools/call = %d, want 1", len(calls))
	}
	params := calls[0].Params
	if params["name"] != "echo" {
		t.Fatalf("params = %#v", params)
	}
	args, _ := params["arguments"].(map[string]any)
	if args["x"].(float64) != 1 {
		t.Fatalf("arguments = %#v", params["arguments"])
	}
	meta, _ := params["_meta"].(map[string]any)
	if meta == nil {
		t.Fatalf("_meta not injected: %#v", params)
	}
	if meta["com.mcp-platform/request-id"] != "req-e2e" {
		t.Fatalf("request-id = %v", meta["com.mcp-platform/request-id"])
	}
	userCtx, _ := meta["com.mcp-platform/user-context"].(map[string]any)
	if userCtx["subject"] != "alice" {
		t.Fatalf("user-context = %#v", userCtx)
	}
}

func TestServeMCPToolsCallPlatformCurrentUser(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	h, _ := newHarness(t, downstream, allAccess)

	_, env := doServe(t, h, "tools/call",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"platform_get_current_user"}}`,
		testUser(), "req-1", "srv-1")
	result := env["result"].(map[string]any)
	structured, ok := result["structuredContent"].(map[string]any)
	if !ok {
		t.Fatalf("structuredContent = %#v", result)
	}
	if structured["subject"] != "alice" || structured["username"] != "alice" {
		t.Fatalf("structuredContent = %#v", structured)
	}
	if len(downstream.seen("tools/call")) != 0 {
		t.Fatal("platform tool must not reach the downstream")
	}
}

func TestServeMCPToolsCallErrors(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	h, _ := newHarness(t, downstream, allAccess)

	// Unknown tool.
	_, env := doServe(t, h, "tools/call",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"nope"}}`,
		testUser(), "req-1", "srv-1")
	assertEnvelope(t, env, 1)
	errObj := env["error"].(map[string]any)
	if int(errObj["code"].(float64)) != -32602 || !strings.Contains(errObj["message"].(string), "Unknown tool") {
		t.Fatalf("unknown tool error = %#v", errObj)
	}

	// Not authorized.
	noCall := func() []contracts.AccessGrant {
		return []contracts.AccessGrant{{
			SubjectType: "authenticated", SubjectID: "*", ServerID: "*", Actions: []string{"discover"},
		}}
	}
	h2 := New(h.registry, mustAuditWriter(t), noCall)
	_, env = doServe(t, h2, "tools/call",
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"echo"}}`,
		testUser(), "req-1", "srv-1")
	errObj = env["error"].(map[string]any)
	if int(errObj["code"].(float64)) != -32602 || !strings.Contains(errObj["message"].(string), "Not authorized") {
		t.Fatalf("auth error = %#v", errObj)
	}

	// Downstream transport failure: the connection dies before answering.
	downstream.killConnections()
	_, env = doServe(t, h, "tools/call",
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo"}}`,
		testUser(), "req-1", "srv-1")
	errObj = env["error"].(map[string]any)
	if int(errObj["code"].(float64)) != -32603 {
		t.Fatalf("downstream failure error = %#v", errObj)
	}
}
