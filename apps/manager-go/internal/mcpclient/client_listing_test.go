package mcpclient

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// TestConnectAndListToolsJSON covers a plain JSON initialize + tools/list round
// trip, the handshake notification, the negotiated protocol header and the list
// cache hint.
func TestConnectAndListToolsJSON(t *testing.T) {
	notified := make(chan struct{}, 1)
	var (
		mu             sync.Mutex
		protocolHeader string
		authHeader     string
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRPCRequest(t, r)
		switch req.Method {
		case "server/discover":
			writeJSONRPCError(w, req.ID, -32601, "legacy peer")
		case "initialize":
			writeJSONRPC(w, req.ID, initializeResultJSON(map[string]any{
				"tools":     map[string]any{},
				"resources": map[string]any{},
				"prompts":   map[string]any{},
			}))
		case "notifications/initialized":
			select {
			case notified <- struct{}{}:
			default:
			}
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			mu.Lock()
			protocolHeader = r.Header.Get(mcpProtocolVersionHeader)
			authHeader = r.Header.Get("Authorization")
			mu.Unlock()
			writeJSONRPC(w, req.ID, map[string]any{
				"tools": []map[string]any{
					{"name": "echo", "description": "Echo input", "inputSchema": map[string]any{"type": "object"}},
					{"name": "add", "title": "Add", "outputSchema": map[string]any{"type": "object"}},
				},
				"ttlMs":      5000,
				"cacheScope": "public",
			})
		default:
			t.Errorf("unexpected method %q", req.Method)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client, err := Connect(context.Background(), server.URL+"/mcp", Options{
		ClientName:    "manager-test",
		ClientVersion: "0.0.1",
		Headers:       map[string]string{"Authorization": "Bearer secret"},
	})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer client.Close()

	select {
	case <-notified:
	default:
		t.Fatal("notifications/initialized was not received during Connect")
	}

	if got := client.NegotiatedVersion(); got != "2025-03-26" {
		t.Errorf("NegotiatedVersion() = %q, want 2025-03-26", got)
	}
	if got := client.ProtocolEra(); got != EraLegacy {
		t.Errorf("ProtocolEra() = %q, want %q", got, EraLegacy)
	}
	if !client.SupportsTools() || !client.SupportsResources() || !client.SupportsPrompts() {
		t.Errorf("capabilities not detected: %v", client.Capabilities())
	}
	if got := client.ServerInfo().Name; got != "test-gateway" {
		t.Errorf("ServerInfo().Name = %q, want test-gateway", got)
	}

	tools, err := client.ListTools(context.Background())
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(tools.Items) != 2 {
		t.Fatalf("len(tools.Items) = %d, want 2", len(tools.Items))
	}
	if tools.Items[0].Name != "echo" || tools.Items[0].Description != "Echo input" {
		t.Errorf("tools.Items[0] = %+v, want echo/Echo input", tools.Items[0])
	}
	if tools.Items[0].InputSchema == nil {
		t.Error("tools.Items[0].InputSchema is nil")
	}
	if tools.Items[1].Name != "add" || tools.Items[1].Title != "Add" {
		t.Errorf("tools.Items[1] = %+v, want add/Add", tools.Items[1])
	}
	if tools.Cache == nil || tools.Cache.TTLMs == nil || *tools.Cache.TTLMs != 5000 {
		t.Errorf("tools.Cache = %+v, want ttlMs 5000", tools.Cache)
	}
	if tools.Cache == nil || tools.Cache.CacheScope != "public" {
		t.Errorf("tools.Cache.CacheScope = %+v, want public", tools.Cache)
	}

	mu.Lock()
	defer mu.Unlock()
	if protocolHeader != "2025-03-26" {
		t.Errorf("%s header = %q, want 2025-03-26", mcpProtocolVersionHeader, protocolHeader)
	}
	if authHeader != "Bearer secret" {
		t.Errorf("Authorization header = %q, want Bearer secret", authHeader)
	}
}

// TestListToolsSSE covers an SSE-framed tools/list response containing several
// data frames, only one of which answers the request id.
func TestListToolsSSE(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRPCRequest(t, r)
		switch req.Method {
		case "server/discover":
			writeJSONRPCError(w, req.ID, -32601, "legacy peer")
		case "initialize":
			writeJSONRPC(w, req.ID, initializeResultJSON(map[string]any{"tools": map[string]any{}}))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			writeSSE(w,
				`{"jsonrpc":"2.0","method":"notifications/progress","params":{"progress":1}}`,
				fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"tools":[{"name":"wrong-id"}]}}`, otherID(req.ID)),
				fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"tools":[{"name":"sse-tool","description":"from sse"}]}}`, string(req.ID)),
				fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"tools":[{"name":"too-late"}]}}`, string(req.ID)),
			)
		default:
			t.Errorf("unexpected method %q", req.Method)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client, err := Connect(context.Background(), server.URL+"/mcp", Options{})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer client.Close()

	tools, err := client.ListTools(context.Background())
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(tools.Items) != 1 {
		t.Fatalf("len(tools.Items) = %d, want 1 (%+v)", len(tools.Items), tools.Items)
	}
	if tools.Items[0].Name != "sse-tool" || tools.Items[0].Description != "from sse" {
		t.Errorf("tools.Items[0] = %+v, want sse-tool/from sse", tools.Items[0])
	}
}

// TestListToolsPagination covers two pages joined through nextCursor.
func TestListToolsPagination(t *testing.T) {
	var (
		mu      sync.Mutex
		cursors []string
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRPCRequest(t, r)
		switch req.Method {
		case "server/discover":
			writeJSONRPCError(w, req.ID, -32601, "legacy peer")
		case "initialize":
			writeJSONRPC(w, req.ID, initializeResultJSON(map[string]any{"tools": map[string]any{}}))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			mu.Lock()
			cursors = append(cursors, req.Params.Cursor)
			mu.Unlock()
			switch req.Params.Cursor {
			case "":
				writeJSONRPC(w, req.ID, map[string]any{
					"tools":      []map[string]any{{"name": "page-one"}},
					"nextCursor": "cursor-2",
					"ttlMs":      1000,
				})
			case "cursor-2":
				writeJSONRPC(w, req.ID, map[string]any{
					"tools": []map[string]any{{"name": "page-two"}},
				})
			default:
				writeJSONRPCError(w, req.ID, -32602, "bad cursor")
			}
		default:
			t.Errorf("unexpected method %q", req.Method)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client, err := Connect(context.Background(), server.URL+"/mcp", Options{})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer client.Close()

	tools, err := client.ListTools(context.Background())
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(tools.Items) != 2 {
		t.Fatalf("len(tools.Items) = %d, want 2 (%+v)", len(tools.Items), tools.Items)
	}
	if tools.Items[0].Name != "page-one" || tools.Items[1].Name != "page-two" {
		t.Errorf("tools.Items = %+v, want page-one then page-two", tools.Items)
	}
	if tools.Cache == nil || tools.Cache.TTLMs == nil || *tools.Cache.TTLMs != 1000 {
		t.Errorf("tools.Cache = %+v, want ttlMs 1000", tools.Cache)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(cursors) != 2 || cursors[0] != "" || cursors[1] != "cursor-2" {
		t.Errorf("cursors = %q, want [\"\" cursor-2]", cursors)
	}
}
