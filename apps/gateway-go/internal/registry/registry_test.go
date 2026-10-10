package registry

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// --- fake downstream MCP server -------------------------------------------
//
// A protocol-faithful stand-in for a downstream MCP server over httptest:
// it answers initialize / notifications/initialized / tools/list /
// resources/list / prompts/list / tools/call and records every JSON-RPC
// request it receives.

type capturedRequest struct {
	Method  string
	Params  map[string]any
	ID      any
	Headers http.Header
}

type fakeMCP struct {
	t    *testing.T
	srv  *httptest.Server
	mu   sync.Mutex
	reqs []capturedRequest

	// knobs, guarded by mu
	initStatus   int    // HTTP status for initialize (default 200)
	initBody     string // raw body for initialize when non-empty
	rpcOverride  func(method string, id any, params map[string]any) (result any, rpcErr *jsonRPCError, raw string)
	tools        []map[string]any
	resources    []map[string]any
	prompts      []map[string]any
	sawProtocolV string
}

func (f *fakeMCP) setLists(tools, resources, prompts []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tools, f.resources, f.prompts = tools, resources, prompts
}

func (f *fakeMCP) setRPCOverride(fn func(method string, id any, params map[string]any) (any, *jsonRPCError, string)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rpcOverride = fn
}

func (f *fakeMCP) protocolVersion() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sawProtocolV
}

func newFakeMCP(t *testing.T) *fakeMCP {
	t.Helper()
	f := &fakeMCP{
		t:          t,
		initStatus: http.StatusOK,
		tools: []map[string]any{
			{
				"name":        "echo",
				"description": "Echo back",
				"inputSchema": map[string]any{"type": "object"},
				"_meta":       map[string]any{"x": "y"},
			},
			{"name": "fail", "description": "Always fails", "inputSchema": map[string]any{"type": "object"}},
		},
		resources: []map[string]any{
			{"uri": "res://one", "name": "One", "mimeType": "text/plain"},
		},
		prompts: []map[string]any{
			{"name": "greet", "description": "Say hi"},
		},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeMCP) handle(w http.ResponseWriter, r *http.Request) {
	var rpc struct {
		ID     any            `json:"id"`
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	body, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(body, &rpc)

	f.mu.Lock()
	f.reqs = append(f.reqs, capturedRequest{
		Method:  rpc.Method,
		Params:  rpc.Params,
		ID:      rpc.ID,
		Headers: r.Header.Clone(),
	})
	if rpc.Method == "initialize" {
		if pv, ok := rpc.Params["protocolVersion"].(string); ok {
			f.sawProtocolV = pv
		}
	}
	initStatus, initBody := f.initStatus, f.initBody
	override := f.rpcOverride
	tools, resources, prompts := f.tools, f.resources, f.prompts
	f.mu.Unlock()

	write := func(result any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}

	if rpc.Method == "initialize" {
		if initBody != "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(initStatus)
			fmt.Fprint(w, initBody)
			return
		}
		if initStatus != http.StatusOK {
			w.WriteHeader(initStatus)
			fmt.Fprintf(w, `{"error":"init failed"}`)
			return
		}
		write(map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "fake-mcp", "version": "1.0"},
		})
		return
	}

	if override != nil {
		if result, rpcErr, raw := override(rpc.Method, rpc.ID, rpc.Params); raw != "" {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, raw)
			return
		} else if rpcErr != nil {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": rpc.ID,
				"error": map[string]any{"code": rpcErr.Code, "message": rpcErr.Message},
			})
			return
		} else if result != nil {
			write(result)
			return
		}
	}

	switch rpc.Method {
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "tools/list":
		write(map[string]any{"tools": tools})
	case "resources/list":
		write(map[string]any{"resources": resources})
	case "prompts/list":
		write(map[string]any{"prompts": prompts})
	case "tools/call":
		write(map[string]any{
			"content": []map[string]any{{"type": "text", "text": "pong:" + fmt.Sprint(rpc.Params["name"])}},
		})
	default:
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": rpc.ID,
			"error": map[string]any{"code": -32601, "message": "method not found"},
		})
	}
}

func (f *fakeMCP) requests() []capturedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]capturedRequest, len(f.reqs))
	copy(out, f.reqs)
	return out
}

func (f *fakeMCP) requestsFor(method string) []capturedRequest {
	var out []capturedRequest
	for _, r := range f.requests() {
		if r.Method == method {
			out = append(out, r)
		}
	}
	return out
}

type jsonRPCError struct {
	Code    int
	Message string
	Data    any
}

// TestConnectionStatusDistinguishesRoutableFromAlive pins the two questions the
// connection state answers, which used to be anonymous string comparisons that
// read as contradictions (`status == "ready" || status == ""` at four sites and
// `status != "error"` at four others).
//
// They are genuinely different: a draining replica is alive (it still holds a
// negotiated session and is finishing accepted work) but must not receive new
// calls. Merging them either routes new work to a retiring replica or drops a
// server whose only replica is draining.
func TestConnectionStatusDistinguishesRoutableFromAlive(t *testing.T) {
	t.Parallel()
	cases := []struct {
		status   ConnectionStatus
		routable bool
		alive    bool
	}{
		{ConnectionReady, true, true},
		// A connection created without a probe (the default connection and test
		// fixtures) is routable.
		{"", true, true},
		{ConnectionDraining, false, true},
		{ConnectionTerminating, false, true},
		{ConnectionError, false, false},
	}
	for _, testCase := range cases {
		if got := testCase.status.Routable(); got != testCase.routable {
			t.Errorf("%q.Routable() = %v, want %v", testCase.status, got, testCase.routable)
		}
		if got := testCase.status.Alive(); got != testCase.alive {
			t.Errorf("%q.Alive() = %v, want %v", testCase.status, got, testCase.alive)
		}
	}
}
