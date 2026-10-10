package node

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/config"
	"github.com/mcp-platform/gateway/internal/registry"
)

// --- fake downstream MCP server -------------------------------------------

type downstreamRequest struct {
	Method  string
	Params  map[string]any
	ID      any
	Headers http.Header
}

type fakeDownstream struct {
	srv *httptest.Server

	mu         sync.Mutex
	requests   []downstreamRequest
	tools      []map[string]any
	taskResult func(method string, params map[string]any) map[string]any

	// protocolVersion and capabilities shape the handshake result. The defaults
	// describe a legacy peer with no extensions.
	protocolVersion string
	capabilities    map[string]any
	// toolsCallResult, when set, replaces the inline tools/call result — this is
	// how a Tasks V2 server answers a call with a task instead of doing the work.
	toolsCallResult map[string]any
	// toolResults answers specific tools by name.
	toolResults map[string]map[string]any
}

// setHandshake makes the fake declare the given protocol version and
// capabilities, and answer tools/call with a task.
func (f *fakeDownstream) setHandshake(protocolVersion string, capabilities map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.protocolVersion = protocolVersion
	f.capabilities = capabilities
}

func (f *fakeDownstream) setToolsCallResult(result map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.toolsCallResult = result
}

func newFakeDownstream(t *testing.T) *fakeDownstream {
	t.Helper()
	f := &fakeDownstream{
		tools: []map[string]any{
			{"name": "echo", "description": "Echo", "inputSchema": map[string]any{"type": "object"}},
		},
		taskResult: func(method string, params map[string]any) map[string]any {
			return map[string]any{"taskId": params["taskId"], "status": "working"}
		},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

// setToolResult makes one named tool answer with a fixed result.
func (f *fakeDownstream) setToolResult(toolName string, result map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.toolResults == nil {
		f.toolResults = make(map[string]map[string]any)
	}
	f.toolResults[toolName] = result
}

func (f *fakeDownstream) setTaskResult(fn func(method string, params map[string]any) map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.taskResult = fn
}

func (f *fakeDownstream) handle(w http.ResponseWriter, r *http.Request) {
	var rpc struct {
		ID     any            `json:"id"`
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	_ = json.NewDecoder(r.Body).Decode(&rpc)

	f.mu.Lock()
	f.requests = append(f.requests, downstreamRequest{
		Method: rpc.Method, Params: rpc.Params, ID: rpc.ID, Headers: r.Header.Clone(),
	})
	tools := f.tools
	taskResult := f.taskResult
	protocolVersion := f.protocolVersion
	capabilities := f.capabilities
	toolsCallResult := f.toolsCallResult
	toolResults := f.toolResults
	f.mu.Unlock()
	if protocolVersion == "" {
		protocolVersion = "2025-03-26"
	}
	if capabilities == nil {
		capabilities = map[string]any{}
	}

	respond := func(result any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}

	switch rpc.Method {
	case "initialize":
		respond(map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities":    capabilities,
			"serverInfo":      map[string]any{"name": "fake-downstream", "version": "1"},
		})
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "tools/list":
		respond(map[string]any{"tools": tools})
	case "tools/call":
		if toolsCallResult != nil {
			respond(toolsCallResult)
			return
		}
		if name, _ := rpc.Params["name"].(string); name != "" {
			if result, ok := toolResults[name]; ok {
				respond(result)
				return
			}
		}
		respond(map[string]any{"content": []map[string]any{{"type": "text", "text": "pong"}}})
	case "tasks/get", "tasks/update", "tasks/cancel", "tasks/result", "tasks/list":
		if res := taskResult(rpc.Method, rpc.Params); res != nil {
			respond(res)
		} else {
			// A nil result means the fake fails the call with a JSON-RPC error.
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": rpc.ID,
				"error": map[string]any{"code": -32000, "message": "downstream boom"},
			})
		}
	default:
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": rpc.ID,
			"error": map[string]any{"code": -32601, "message": "method not found"},
		})
	}
}

// seenMethod returns the requests for one JSON-RPC method.
func (f *fakeDownstream) seenMethod(method string) []downstreamRequest {
	var out []downstreamRequest
	for _, request := range f.seen() {
		if request.Method == method {
			out = append(out, request)
		}
	}
	return out
}

func (f *fakeDownstream) seen() []downstreamRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]downstreamRequest, len(f.requests))
	copy(out, f.requests)
	return out
}

// --- test node harness -----------------------------------------------------

func allAccess() []contracts.AccessGrant {
	return []contracts.AccessGrant{{
		SubjectType: "authenticated", SubjectID: "*", ServerID: "*", Actions: []string{"discover", "call"},
	}}
}

func testUser() *contracts.UserContext {
	return &contracts.UserContext{
		Subject: "alice", Username: "alice",
		Groups: []string{"devs"}, Roles: []string{"editor"},
		Issuer: "https://issuer", Audience: []string{"mcp"},
	}
}

// newTestNode builds a Node exactly like New()+Start() would, minus the
// listener and the snapshot subscription: the test drives n.serve directly.
func newTestNode(t *testing.T, mutate func(*config.Config)) *Node {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{
		Port:                0,
		ControlAddress:      "http://127.0.0.1:1",
		PollInterval:        20 * time.Millisecond,
		LKGPath:             filepath.Join(dir, "lkg.json"),
		AuditPath:           filepath.Join(dir, "audit.jsonl"),
		TaskStoreEnabled:    true,
		TaskTTL:             time.Hour,
		TaskOrphanGrace:     time.Minute,
		TaskSecret:          "test-task-secret",
		AdmissionMode:       "off",
		AdmissionMaxQueue:   4,
		AdmissionSyncWaitMs: 100,
		MetricsEnabled:      true,
		DevAuth:             true,
		// Production defaults to spreading stateless calls; the harness has to
		// match, or a test would exercise a configuration nobody deploys.
		SpreadStatelessCalls: true,
	}
	if mutate != nil {
		mutate(cfg)
	}
	n, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Mirror Start()'s bootstrap without binding a port, through the same
	// authenticator resolution Start uses.
	n.mu.Lock()
	if err := n.buildAuthenticator(nil); err != nil {
		n.mu.Unlock()
		t.Fatalf("buildAuthenticator: %v", err)
	}
	n.gatewayHandler = n.buildGatewayHandler()
	n.mu.Unlock()

	t.Cleanup(func() {
		// Note: Node.Close() cannot be used here — it blocks forever unless
		// Start() ran, because control.Client.Close waits on a `done` channel
		// that only the subscription loop closes (control/client.go:77-82).
		// See the report; pinned as a lifecycle gap.
		_ = n.auditWriter.Close()
		n.reg.CloseAll()
		if n.tasks != nil {
			_ = n.tasks.Close()
		}
	})
	return n
}

// registerServer loads a connected downstream into the node's registry and
// publishes the matching grants document.
func registerServer(t *testing.T, n *Node, id string, downstream *fakeDownstream, expose bool) {
	t.Helper()
	err := n.reg.Reload(context.Background(), id, registry.RouteConfig{
		DisplayName: id,
		URL:         downstream.srv.URL,
		Transport:   "http",
		Expose:      expose,
		Enabled:     true,
	})
	if err != nil {
		t.Fatalf("Reload: %v", err)
	}
	setDocument(n, allAccess())
}

func setDocument(n *Node, grants []contracts.AccessGrant) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.document == nil {
		n.document = &contracts.RoutesDocument{Publications: map[string]contracts.RouteToolPublication{}}
	}
	n.document.Grants = grants
}

// registerServerWithGrants registers an exposed, connected server and then
// replaces the grants document with the given set.
func registerServerWithGrants(t *testing.T, n *Node, id string, downstream *fakeDownstream, grants []contracts.AccessGrant) {
	t.Helper()
	registerServer(t, n, id, downstream, true)
	setDocument(n, grants)
}

func doServe(t *testing.T, n *Node, method, path, body string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	w := httptest.NewRecorder()
	// Drive the real routing table rather than a handler directly: calling
	// the handler would prove the handler works, not that its path reaches it.
	n.handler().ServeHTTP(w, req)
	return w
}

func decodeJSON(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("response not JSON: %v\n%s", err, w.Body.String())
	}
	return out
}
