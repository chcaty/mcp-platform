package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/audit"
	"github.com/mcp-platform/gateway/internal/registry"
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
