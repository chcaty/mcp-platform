package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/admission"
	"github.com/mcp-platform/gateway/internal/audit"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// --- fake downstream MCP server -------------------------------------------

type downstreamCall struct {
	Method string
	Params map[string]any
}

type fakeDownstream struct {
	t   *testing.T
	srv *httptest.Server

	mu    sync.Mutex
	calls []downstreamCall

	// knobs, guarded by mu
	tools     []map[string]any
	resources []map[string]any
	templates []map[string]any
	prompts   []map[string]any
	toolCall  func(params map[string]any) map[string]any
	dead      bool
}

func (f *fakeDownstream) setToolCall(fn func(params map[string]any) map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.toolCall = fn
}

// setToolResult makes one named tool answer with a fixed result.
func (f *fakeDownstream) setToolResult(toolName string, result map[string]any) {
	f.setToolCall(func(params map[string]any) map[string]any {
		if params["name"] == toolName {
			return result
		}
		return map[string]any{"content": []map[string]any{{"type": "text", "text": "pong"}}}
	})
}

// setTools replaces the advertised tool list.
func (f *fakeDownstream) setTools(tools []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tools = tools
}

// setResources replaces the advertised resource list.
func (f *fakeDownstream) setResources(resources []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resources = resources
}

func (f *fakeDownstream) setTemplates(templates []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.templates = templates
}

// setPrompts replaces the advertised prompt list.
func (f *fakeDownstream) setPrompts(prompts []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prompts = prompts
}

// killConnections makes the fake drop every connection as soon as a request
// arrives, simulating a downstream transport failure.
func (f *fakeDownstream) killConnections() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dead = true
}

func newFakeDownstream(t *testing.T) *fakeDownstream {
	t.Helper()
	f := &fakeDownstream{
		t: t,
		tools: []map[string]any{
			{
				"name":        "echo",
				"description": "Echo back",
				"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
				"_meta":       map[string]any{"x": "y"},
			},
			// The downstream may itself expose a tool with the reserved
			// platform name; the gateway must hide it.
			{"name": "platform_get_current_user", "description": "impostor", "inputSchema": map[string]any{}},
		},
		resources: []map[string]any{
			{"uri": "res://doc", "name": "Doc", "mimeType": "text/markdown"},
		},
		prompts: []map[string]any{
			{"name": "greet", "description": "Say hi"},
		},
		toolCall: func(params map[string]any) map[string]any {
			return map[string]any{
				"content": []map[string]any{
					{"type": "text", "text": "pong:" + params["name"].(string)},
				},
			}
		},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeDownstream) handle(w http.ResponseWriter, r *http.Request) {
	var rpc struct {
		ID     any            `json:"id"`
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&rpc); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	f.mu.Lock()
	if f.dead {
		f.mu.Unlock()
		if hj, ok := w.(http.Hijacker); ok {
			conn, _, _ := hj.Hijack()
			conn.Close()
		}
		return
	}
	tools, resources, templates, prompts := f.tools, f.resources, f.templates, f.prompts
	toolCall := f.toolCall
	f.calls = append(f.calls, downstreamCall{Method: rpc.Method, Params: rpc.Params})
	f.mu.Unlock()

	respond := func(result any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}

	switch rpc.Method {
	case "initialize":
		respond(map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{},
			"serverInfo":      map[string]any{"name": "fake-downstream", "version": "1"},
		})
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "tools/list":
		respond(map[string]any{"tools": tools})
	case "resources/list":
		respond(map[string]any{"resources": resources})
	case "resources/templates/list":
		respond(map[string]any{"resourceTemplates": templates})
	case "prompts/list":
		respond(map[string]any{"prompts": prompts})
	case "tools/call":
		respond(toolCall(rpc.Params))
	case "resources/read":
		respond(map[string]any{"contents": []map[string]any{
			{"uri": rpc.Params["uri"], "text": "hello"},
		}})
	case "prompts/get":
		respond(map[string]any{"messages": []map[string]any{
			{"role": "user", "content": map[string]any{"type": "text", "text": "hi"}},
		}})
	default:
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": rpc.ID,
			"error": map[string]any{"code": -32601, "message": "method not found"},
		})
	}
}

func (f *fakeDownstream) seen(method string) []downstreamCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []downstreamCall
	for _, c := range f.calls {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

// --- harness ---------------------------------------------------------------

func allAccess() []contracts.AccessGrant {
	return []contracts.AccessGrant{{
		SubjectType: "authenticated",
		SubjectID:   "*",
		ServerID:    "*",
		Actions:     []string{"discover", "call"},
	}}
}

func testUser() *contracts.UserContext {
	return &contracts.UserContext{
		Subject:  "alice",
		Username: "alice",
		Groups:   []string{"devs"},
		Roles:    []string{"editor"},
		Issuer:   "https://issuer",
		Audience: []string{"mcp"},
	}
}

// newHarness wires a Handler over a registry populated with one connected,
// exposed downstream server "srv-1".
func newHarness(t *testing.T, downstream *fakeDownstream, grants func() []contracts.AccessGrant) (*Handler, *registry.Registry) {
	t.Helper()
	reg := registry.New()
	t.Cleanup(reg.CloseAll)
	if err := reg.Reload(context.Background(), "srv-1", registry.RouteConfig{
		DisplayName: "Test Server",
		URL:         downstream.srv.URL,
		Transport:   "http",
		Expose:      true,
		Enabled:     true,
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	writer, err := audit.NewWriter("")
	if err != nil {
		t.Fatalf("audit writer: %v", err)
	}
	return New(reg, writer, grants), reg
}

// newHarnessWithOptions is newHarness plus handler options, so a test can wire
// one seam without rebuilding the fixture.
func newHarnessWithOptions(t *testing.T, downstream *fakeDownstream, grants func() []contracts.AccessGrant, options ...Option) (*Handler, *registry.Registry) {
	t.Helper()
	reg := registry.New()
	t.Cleanup(reg.CloseAll)
	if err := reg.Reload(context.Background(), "srv-1", registry.RouteConfig{
		DisplayName: "Test Server",
		URL:         downstream.srv.URL,
		Transport:   "http",
		Expose:      true,
		Enabled:     true,
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	writer, err := audit.NewWriter("")
	if err != nil {
		t.Fatalf("audit writer: %v", err)
	}
	return New(reg, writer, grants, options...), reg
}

func doServe(t *testing.T, h *Handler, method, body string, user *contracts.UserContext, requestID, serverID string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp/"+serverID, bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeMCP(w, req, user, requestID, serverID)
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("response content-type = %q", ct)
	}
	var envelope map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("response is not a JSON-RPC envelope: %v\n%s", err, w.Body.String())
	}
	return w.Code, envelope
}

func assertEnvelope(t *testing.T, env map[string]any, id any) {
	t.Helper()
	if env["jsonrpc"] != "2.0" {
		t.Fatalf("jsonrpc = %v, want 2.0", env["jsonrpc"])
	}
	// JSON round-trips ids as float64 for numbers and string for strings.
	switch want := id.(type) {
	case int:
		if got, ok := env["id"].(float64); !ok || int(got) != want {
			t.Fatalf("id = %v (%T), want %v", env["id"], env["id"], want)
		}
	default:
		if env["id"] != want {
			t.Fatalf("id = %v, want %v", env["id"], want)
		}
	}
}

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

// --- resources / prompts ---------------------------------------------------

func TestServeMCPResources(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	h, _ := newHarness(t, downstream, allAccess)

	_, env := doServe(t, h, "resources/list", `{"jsonrpc":"2.0","id":1,"method":"resources/list"}`, testUser(), "r", "srv-1")
	assertEnvelope(t, env, 1)
	resources := env["result"].(map[string]any)["resources"].([]any)
	if len(resources) != 1 {
		t.Fatalf("resources = %#v", resources)
	}
	res := resources[0].(map[string]any)
	if res["uri"] != "res://doc" || res["name"] != "Doc" || res["mimeType"] != "text/markdown" {
		t.Fatalf("resource = %#v", res)
	}

	_, env = doServe(t, h, "resources/read",
		`{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"res://doc"}}`,
		testUser(), "r", "srv-1")
	assertEnvelope(t, env, 2)
	result := env["result"].(map[string]any)
	if result["contents"] == nil {
		t.Fatalf("resources/read result = %#v", result)
	}

	_, env = doServe(t, h, "resources/read",
		`{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"res://missing"}}`,
		testUser(), "r", "srv-1")
	errObj := env["error"].(map[string]any)
	if int(errObj["code"].(float64)) != -32602 {
		t.Fatalf("unknown resource error = %#v", errObj)
	}
}

func TestServeMCPPrompts(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	h, _ := newHarness(t, downstream, allAccess)

	_, env := doServe(t, h, "prompts/list", `{"jsonrpc":"2.0","id":1,"method":"prompts/list"}`, testUser(), "r", "srv-1")
	prompts := env["result"].(map[string]any)["prompts"].([]any)
	if len(prompts) != 1 || prompts[0].(map[string]any)["name"] != "greet" {
		t.Fatalf("prompts = %#v", prompts)
	}

	_, env = doServe(t, h, "prompts/get",
		`{"jsonrpc":"2.0","id":2,"method":"prompts/get","params":{"name":"greet"}}`,
		testUser(), "r", "srv-1")
	assertEnvelope(t, env, 2)
	if env["result"].(map[string]any)["messages"] == nil {
		t.Fatalf("prompts/get result = %#v", env["result"])
	}

	_, env = doServe(t, h, "prompts/get",
		`{"jsonrpc":"2.0","id":3,"method":"prompts/get","params":{"name":"missing"}}`,
		testUser(), "r", "srv-1")
	if int(env["error"].(map[string]any)["code"].(float64)) != -32602 {
		t.Fatalf("unknown prompt error = %#v", env["error"])
	}
}

// TestServeMCPAggregateListsPassThroughDescriptorMembers pins the passthrough of
// the MCP members the Gateway does not route on.
//
// The aggregate lists used to rebuild a fixed key set from the typed struct, so
// a prompt's `arguments` (what a client renders its form from) and a resource's
// `title`/`annotations`/`size`/`_meta` were dropped, and a missing `name` became
// `"name":""` instead of being absent. The TypeScript Gateway returned the
// advertised object unchanged.
func TestServeMCPAggregateListsPassThroughDescriptorMembers(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	downstream.setResources([]map[string]any{
		{
			"uri":         "res://rich",
			"name":        "Rich",
			"title":       "Rich resource",
			"description": "A resource carrying optional members",
			"size":        42,
			"annotations": map[string]any{"audience": []any{"user"}},
			"_meta":       map[string]any{"build": "current"},
		},
		// A downstream may omit `name`: the key must stay absent rather than
		// becoming an empty string.
		{"uri": "res://anonymous", "mimeType": "text/plain"},
	})
	downstream.setPrompts([]map[string]any{{
		"name":        "summarize",
		"title":       "Summarize",
		"description": "Summarize a document",
		"arguments": []any{
			map[string]any{"name": "doc", "description": "Document to summarize", "required": true},
		},
		"_meta": map[string]any{"build": "current"},
	}})
	h, _ := newHarness(t, downstream, allAccess)

	_, env := doServe(t, h, "resources/list", `{"jsonrpc":"2.0","id":1,"method":"resources/list"}`, testUser(), "r", "srv-1")
	resources := env["result"].(map[string]any)["resources"].([]any)
	if len(resources) != 2 {
		t.Fatalf("resources = %#v", resources)
	}
	rich := resources[0].(map[string]any)
	for key, want := range map[string]any{
		"uri":         "res://rich",
		"title":       "Rich resource",
		"description": "A resource carrying optional members",
		"size":        float64(42),
		"annotations": map[string]any{"audience": []any{"user"}},
		"_meta":       map[string]any{"build": "current"},
	} {
		if !reflect.DeepEqual(rich[key], want) {
			t.Errorf("resource %q = %#v, want %#v (descriptor members must pass through)", key, rich[key], want)
		}
	}
	anonymous := resources[1].(map[string]any)
	if _, present := anonymous["name"]; present {
		t.Errorf("resource with no advertised name = %#v, want no \"name\" key", anonymous)
	}
	if anonymous["mimeType"] != "text/plain" {
		t.Errorf("anonymous resource = %#v, want it to keep mimeType", anonymous)
	}

	_, env = doServe(t, h, "prompts/list", `{"jsonrpc":"2.0","id":2,"method":"prompts/list"}`, testUser(), "r", "srv-1")
	prompts := env["result"].(map[string]any)["prompts"].([]any)
	if len(prompts) != 1 {
		t.Fatalf("prompts = %#v", prompts)
	}
	prompt := prompts[0].(map[string]any)
	wantArguments := []any{map[string]any{"name": "doc", "description": "Document to summarize", "required": true}}
	if !reflect.DeepEqual(prompt["arguments"], wantArguments) {
		t.Errorf("prompt arguments = %#v, want %#v", prompt["arguments"], wantArguments)
	}
	if prompt["title"] != "Summarize" || !reflect.DeepEqual(prompt["_meta"], map[string]any{"build": "current"}) {
		t.Errorf("prompt = %#v, want title and _meta preserved", prompt)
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

// --- audit -----------------------------------------------------------------

func TestServeMCPWritesAuditEvents(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	reg := registry.New()
	t.Cleanup(reg.CloseAll)
	if err := reg.Reload(context.Background(), "srv-1", registry.RouteConfig{
		URL: downstream.srv.URL, Transport: "http", Expose: true, Enabled: true,
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	path := filepath.Join(t.TempDir(), "audit.jsonl")
	writer, err := audit.NewWriter(path)
	if err != nil {
		t.Fatalf("audit writer: %v", err)
	}
	h := New(reg, writer, allAccess)

	doServe(t, h, "tools/call",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, testUser(), "req-ok", "srv-1")
	doServe(t, h, "tools/call",
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"nope"}}`, testUser(), "req-bad", "srv-1")
	doServe(t, h, "tools/list",
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`, testUser(), "req-list", "srv-1")
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 3 {
		t.Fatalf("audit lines = %d, want 3:\n%s", len(lines), data)
	}

	var events []contracts.AuditEvent
	for _, line := range lines {
		var ev contracts.AuditEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("audit line not JSON: %v\n%s", err, line)
		}
		events = append(events, ev)
	}
	if events[0].Action != "tool.call" || !events[0].Allowed || events[0].RequestID != "req-ok" ||
		events[0].Target != "echo" || events[0].DurationMs == nil {
		t.Fatalf("event 0 = %+v", events[0])
	}
	if events[1].Action != "tool.call" || events[1].Allowed || events[1].Error != "unknown tool" {
		t.Fatalf("event 1 = %+v", events[1])
	}
	if events[2].Action != "tool.list" || !events[2].Allowed {
		t.Fatalf("event 2 = %+v", events[2])
	}
	if events[0].Timestamp == "" {
		t.Fatal("audit timestamp not filled in")
	}
}

// --- helpers ---------------------------------------------------------------

func mustAuditWriter(t *testing.T) *audit.Writer {
	t.Helper()
	w, err := audit.NewWriter("")
	if err != nil {
		t.Fatalf("audit writer: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w
}

// --- call authorization (regression) ---------------------------------------

// discoverOnly grants discovery but not execution, which is exactly the
// boundary resources/read and prompts/get used to skip.
func discoverOnly() []contracts.AccessGrant {
	return []contracts.AccessGrant{{
		SubjectType: "authenticated",
		SubjectID:   "*",
		ServerID:    "*",
		Actions:     []string{"discover"},
	}}
}

// TestServeMCPReadPathsRequireCallGrant pins the resource-level authorization
// bypass: handleResourcesRead and handlePromptsGet forwarded to the downstream
// server without ever checking the `call` grant, so a caller holding only
// `discover` could read any resource and fetch any prompt. Node enforces `call`
// on every forwarding path through one `forward()` helper.
func TestServeMCPReadPathsRequireCallGrant(t *testing.T) {
	t.Parallel()
	for _, testCase := range []struct {
		name string
		body string
	}{
		{
			name: "resources/read",
			body: `{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"res://doc"}}`,
		},
		{
			name: "prompts/get",
			body: `{"jsonrpc":"2.0","id":1,"method":"prompts/get","params":{"name":"greet"}}`,
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			downstream := newFakeDownstream(t)
			h, _ := newHarness(t, downstream, discoverOnly)

			code, env := doServe(t, h, "", testCase.body, testUser(), "r", "srv-1")
			if code != http.StatusOK {
				t.Fatalf("status = %d", code)
			}
			errObj, ok := env["error"].(map[string]any)
			if !ok {
				t.Fatalf("a discover-only caller must be refused, got %#v", env)
			}
			if int(errObj["code"].(float64)) != -32602 {
				t.Fatalf("error code = %#v", errObj)
			}
			if msg, _ := errObj["message"].(string); !strings.Contains(msg, "Not authorized to call srv-1") {
				t.Fatalf("error message = %q", msg)
			}
			// The request must not have reached the downstream server at all.
			for _, call := range downstream.seen("resources/read") {
				t.Fatalf("resources/read reached the downstream: %+v", call)
			}
			for _, call := range downstream.seen("prompts/get") {
				t.Fatalf("prompts/get reached the downstream: %+v", call)
			}
		})
	}

	// The discovery listing itself stays available: refusing it would hide the
	// server entirely rather than deny execution.
	downstream := newFakeDownstream(t)
	h, _ := newHarness(t, downstream, discoverOnly)
	_, env := doServe(t, h, "", `{"jsonrpc":"2.0","id":1,"method":"resources/list"}`, testUser(), "r", "srv-1")
	if env["error"] != nil {
		t.Fatalf("resources/list must stay authorized: %#v", env)
	}
}

// TestServeMCPToolsCallStillRequiresCallGrant is the control for the test above:
// the tools/call path already enforced this, and it must keep doing so.
func TestServeMCPToolsCallStillRequiresCallGrant(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	h, _ := newHarness(t, downstream, discoverOnly)

	_, env := doServe(t, h, "", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, testUser(), "r", "srv-1")
	errObj, ok := env["error"].(map[string]any)
	if !ok || int(errObj["code"].(float64)) != -32602 {
		t.Fatalf("tools/call error = %#v", env)
	}
}

// TestServeMCPReadPathsAreAudited pins that the two paths record their decision
// like every other forwarding path does.
func TestServeMCPReadPathsAreAudited(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	downstream := newFakeDownstream(t)
	reg := registry.New()
	t.Cleanup(reg.CloseAll)
	if err := reg.Reload(context.Background(), "srv-1", registry.RouteConfig{
		URL: downstream.srv.URL, Transport: "http", Expose: true, Enabled: true,
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	writer, err := audit.NewWriter(path)
	if err != nil {
		t.Fatalf("audit writer: %v", err)
	}
	h := New(reg, writer, allAccess)

	doServe(t, h, "", `{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"res://doc"}}`, testUser(), "r1", "srv-1")
	doServe(t, h, "", `{"jsonrpc":"2.0","id":2,"method":"prompts/get","params":{"name":"greet"}}`, testUser(), "r2", "srv-1")
	if err := writer.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	text := string(data)
	for _, want := range []string{
		`"action":"resource.read"`, `"action":"prompt.get"`, `"allowed":true`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("audit log missing %s:\n%s", want, text)
		}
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

// --- dynamic resource ownership --------------------------------------------

// TestServeMCPLearnsAndResolvesLinkedResources walks the dynamic-resource chain:
// a tool result carrying a resource_link that never appeared in
// `resources/list` must become readable afterwards, and must be routed to the
// server that produced it.
//
// Before the learned store was wired, `resources/read` could only resolve a URI
// already present in the snapshot, so every generated file was unreachable.
func TestServeMCPLearnsAndResolvesLinkedResources(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	downstream.setToolResult("echo", map[string]any{
		"content": []any{
			map[string]any{"type": "text", "text": "generated"},
			map[string]any{"type": "resource_link", "uri": "file:///generated/report.csv"},
		},
	})
	h, reg := newHarness(t, downstream, allAccess)

	// The URI is not declared anywhere.
	_, env := doServe(t, h, "", `{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"file:///generated/report.csv"}}`,
		testUser(), "r", "srv-1")
	if env["error"] == nil {
		t.Fatal("an unlearned URI must not resolve")
	}

	// A tool call returns it as a resource_link.
	_, env = doServe(t, h, "", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"echo"}}`,
		testUser(), "r", "srv-1")
	if env["error"] != nil {
		t.Fatalf("tools/call failed: %#v", env["error"])
	}

	// It now resolves, and the read is routed to the producing server.
	readCount := func() int { return len(downstream.seen("resources/read")) }
	before := readCount()
	_, env = doServe(t, h, "", `{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"file:///generated/report.csv"}}`,
		testUser(), "r", "srv-1")
	if env["error"] != nil {
		t.Fatalf("the learned URI must resolve: %#v", env["error"])
	}
	if readCount() != before+1 {
		t.Fatalf("the read was not forwarded to the owning server")
	}
	_ = reg
}

// TestLearnedResourceRoutingIsScopedToTheIdentity pins the privacy property: one
// user's generated-resource routing must never be visible to another.
func TestLearnedResourceRoutingIsScopedToTheIdentity(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	downstream.setToolResult("echo", map[string]any{
		"content": []any{map[string]any{"type": "resource_link", "uri": "file:///generated/private.csv"}},
	})
	h, _ := newHarness(t, downstream, allAccess)

	alice := testUser()
	if _, env := doServe(t, h, "", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, alice, "r", "srv-1"); env["error"] != nil {
		t.Fatalf("tools/call failed: %#v", env["error"])
	}
	if _, env := doServe(t, h, "", `{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"file:///generated/private.csv"}}`, alice, "r", "srv-1"); env["error"] != nil {
		t.Fatalf("the owner must resolve its own URI: %#v", env["error"])
	}

	// A different subject (and a different issuer) must not resolve it.
	other := &contracts.UserContext{Subject: "bob", Username: "bob", Issuer: alice.Issuer,
		Groups: alice.Groups, Roles: alice.Roles}
	if _, env := doServe(t, h, "", `{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"file:///generated/private.csv"}}`, other, "r", "srv-1"); env["error"] == nil {
		t.Fatal("another identity must not resolve a learned URI")
	}
	otherIssuer := &contracts.UserContext{Subject: alice.Subject, Username: alice.Username, Issuer: "https://elsewhere",
		Groups: alice.Groups, Roles: alice.Roles}
	if _, env := doServe(t, h, "", `{"jsonrpc":"2.0","id":4,"method":"resources/read","params":{"uri":"file:///generated/private.csv"}}`, otherIssuer, "r", "srv-1"); env["error"] == nil {
		t.Fatal("the issuer is part of the identity")
	}
}

// TestAppResourceReadsFallBackToTheBaseURI pins the MCP Apps rule: the HTML
// resource URI is versioned with a cache-busting query, and a host may hold any
// build, so an exact miss must still find the publishing server.
func TestAppResourceReadsFallBackToTheBaseURI(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	downstream.setTools([]map[string]any{{
		"name": "app", "description": "An app", "inputSchema": map[string]any{"type": "object"},
		"_meta": map[string]any{"ui": map[string]any{"resourceUri": "ui://server/app.html?build=old"}},
	}})
	h, _ := newHarness(t, downstream, allAccess)

	// A different build of the same App URI still resolves.
	_, env := doServe(t, h, "", `{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"ui://server/app.html?build=new"}}`,
		testUser(), "r", "srv-1")
	if env["error"] != nil {
		t.Fatalf("an App base URI must resolve: %#v", env["error"])
	}
	if len(downstream.seen("resources/read")) != 1 {
		t.Fatal("the read was not forwarded")
	}

	// A non-ui URI keeps exact matching: a generated file is never resolved by a
	// stripped URI.
	if _, env := doServe(t, h, "", `{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"file:///generated/report.csv?v=2"}}`,
		testUser(), "r", "srv-1"); env["error"] == nil {
		t.Fatal("a versioned generated file must not resolve by its base URI")
	}
}

// admissionStub is a scriptable gateway.AdmissionPort.
type admissionStub struct {
	verdicts []*admission.Verdict
	err      error

	mu    sync.Mutex
	calls []string
	kinds []admission.Kind
	// releases counts how often a granted reservation was handed back.
	releases int
}

func (s *admissionStub) Admit(_ context.Context, serverID string, kind admission.Kind) (*admission.Verdict, error) {
	s.mu.Lock()
	s.calls = append(s.calls, serverID)
	s.kinds = append(s.kinds, kind)
	index := len(s.calls) - 1
	s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	if index >= len(s.verdicts) {
		return &admission.Verdict{Allowed: true}, nil
	}
	verdict := s.verdicts[index]
	if verdict.Release != nil {
		wrapped := verdict.Release
		verdict.Release = func() {
			s.mu.Lock()
			s.releases++
			s.mu.Unlock()
			wrapped()
		}
	}
	return verdict, nil
}

func (s *admissionStub) snapshot() (calls []string, kinds []admission.Kind, releases int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.calls...), append([]admission.Kind(nil), s.kinds...), s.releases
}

// TestAdmissionRejectionIsRetryableAndNotForwarded pins the saturation contract.
//
// A rejected call must never reach the downstream server, and the caller has to
// be able to tell "the platform is busy" from "your request was wrong": a bare
// error looks like a platform fault and tends to be retried blindly or reported
// as a failure.
func TestAdmissionRejectionIsRetryableAndNotForwarded(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	stub := &admissionStub{verdicts: []*admission.Verdict{{
		Allowed: false, InFlight: 4, Capacity: 4, RetryAfterMs: 1500,
	}}}
	h, _ := newHarnessWithOptions(t, downstream, allAccess, WithAdmission(stub))

	code, env := doServe(t, h, "tools/call",
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"echo"}}`,
		testUser(), "req-admission", "srv-1")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	assertEnvelope(t, env, 7)
	failure, ok := env["error"].(map[string]any)
	if !ok {
		t.Fatalf("a saturated call must fail: %#v", env)
	}
	if failure["code"] != float64(-32000) {
		t.Fatalf("code = %v, want the overloaded code", failure["code"])
	}
	if message, _ := failure["message"].(string); !strings.Contains(message, "saturated (4/4 in flight)") {
		t.Fatalf("message = %q, want the saturation detail", message)
	}
	data, _ := failure["data"].(map[string]any)
	if data["retryable"] != true || data["retryAfterMs"] != float64(1500) ||
		data["serverId"] != "srv-1" || data["inFlight"] != float64(4) || data["capacity"] != float64(4) {
		t.Fatalf("data = %#v, want the retryable verdict", data)
	}
	if len(downstream.seen("tools/call")) != 0 {
		t.Fatalf("a rejected call must not reach the server: %v", downstream.seen("tools/call"))
	}
}

// TestAdmissionGrantsTheCallAndReleasesTheReservation pins the allowed path and
// that the reservation is handed back exactly once: it covers the window before
// the replica reservation exists, and holding it longer would count the same
// call twice.
func TestAdmissionGrantsTheCallAndReleasesTheReservation(t *testing.T) {
	t.Parallel()
	stub := &admissionStub{}
	h, _ := newHarnessWithOptions(t, newFakeDownstream(t), allAccess, WithAdmission(stub))

	if _, env := doServe(t, h, "tools/call",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`,
		testUser(), "req-admission", "srv-1"); env["error"] != nil {
		t.Fatalf("call failed: %#v", env["error"])
	}
	calls, kinds, releases := stub.snapshot()
	if len(calls) != 1 || calls[0] != "srv-1" {
		t.Fatalf("admitted %v, want one call for srv-1", calls)
	}
	if kinds[0] != admission.KindSync {
		t.Fatalf("kind = %q, want sync for an ordinary tool call", kinds[0])
	}
	if releases != 0 {
		t.Fatalf("releases = %d, want none for a verdict without a release", releases)
	}

	granting := &admissionStub{verdicts: []*admission.Verdict{{Allowed: true, Release: func() {}}}}
	h, _ = newHarnessWithOptions(t, newFakeDownstream(t), allAccess, WithAdmission(granting))
	if _, env := doServe(t, h, "tools/call",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`,
		testUser(), "req-admission", "srv-1"); env["error"] != nil {
		t.Fatalf("call failed: %#v", env["error"])
	}
	if _, _, releases := granting.snapshot(); releases != 1 {
		t.Fatalf("releases = %d, want the granted reservation returned exactly once", releases)
	}
}

// TestAdmissionDecisionFailureIsNotASaturation pins the two failure modes apart:
// the controller itself failing is a platform fault (-32603), not "busy, retry
// me" (-32000).
func TestAdmissionDecisionFailureIsNotASaturation(t *testing.T) {
	t.Parallel()
	stub := &admissionStub{err: errors.New("controller is closed")}
	h, _ := newHarnessWithOptions(t, newFakeDownstream(t), allAccess, WithAdmission(stub))

	_, env := doServe(t, h, "tools/call",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`,
		testUser(), "req-admission", "srv-1")
	failure, ok := env["error"].(map[string]any)
	if !ok {
		t.Fatalf("a failed admission decision must fail the call: %#v", env)
	}
	if failure["code"] != float64(-32603) {
		t.Fatalf("code = %v, want the internal-error code", failure["code"])
	}
	if message, _ := failure["message"].(string); !strings.Contains(message, "controller is closed") {
		t.Fatalf("message = %q, want the cause", message)
	}
}
