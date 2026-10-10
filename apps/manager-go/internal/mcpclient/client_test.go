package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// --- test helpers ---

// rpcRequest is the subset of a JSON-RPC request the test servers inspect.
type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		Cursor string `json:"cursor"`
	} `json:"params"`
}

func decodeRPCRequest(t *testing.T, r *http.Request) rpcRequest {
	t.Helper()
	var req rpcRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		t.Errorf("decode request: %v", err)
	}
	return req
}

// initializeResultJSON is the handshake result every test server returns.
func initializeResultJSON(capabilities map[string]any) map[string]any {
	return map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    capabilities,
		"serverInfo":      map[string]any{"name": "test-gateway", "version": "1.0.0"},
	}
}

func writeJSONRPC(w http.ResponseWriter, id json.RawMessage, result any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
}

func writeJSONRPCError(w http.ResponseWriter, id json.RawMessage, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": message},
	})
}

// writeSSE writes each frame as its own SSE event.
func writeSSE(w http.ResponseWriter, frames ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	for _, frame := range frames {
		fmt.Fprintf(w, "data: %s\n\n", frame)
	}
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}

// otherID returns a request id different from id.
func otherID(id json.RawMessage) string {
	if string(id) == "1" {
		return "2"
	}
	return "1"
}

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

// TestListToolsRPCError covers a JSON-RPC error response.
func TestListToolsRPCError(t *testing.T) {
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
			writeJSONRPCError(w, req.ID, -32601, "Method not found: tools/list")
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
	if err == nil {
		t.Fatal("ListTools: expected an error")
	}
	if !strings.Contains(err.Error(), "-32601") {
		t.Errorf("error %q does not mention the code -32601", err)
	}
	if !strings.Contains(err.Error(), "Method not found") {
		t.Errorf("error %q does not mention the server message", err)
	}
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) {
		t.Fatalf("error %v is not an *RPCError", err)
	}
	if rpcErr.Code != -32601 {
		t.Errorf("rpcErr.Code = %d, want -32601", rpcErr.Code)
	}
	if tools.Items == nil {
		t.Error("tools.Items is nil after an error, want an empty slice")
	}
}

// TestConnectUnauthorized covers an HTTP 401 from the Gateway.
func TestConnectUnauthorized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"Unauthorized"}`))
	}))
	defer server.Close()

	client, err := Connect(context.Background(), server.URL+"/mcp", Options{})
	if err == nil {
		client.Close()
		t.Fatal("Connect: expected an error")
	}
	if !strings.Contains(err.Error(), "401") {
		t.Errorf("error %q does not mention 401", err)
	}
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("error %v is not an *HTTPError", err)
	}
	if httpErr.StatusCode != http.StatusUnauthorized {
		t.Errorf("httpErr.StatusCode = %d, want 401", httpErr.StatusCode)
	}
}

// TestListWithoutCapability covers the capabilityList(false) -> [] behaviour: an
// unadvertised capability yields an empty, non-nil slice and no request.
func TestListWithoutCapability(t *testing.T) {
	var mu sync.Mutex
	listCalls := 0

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRPCRequest(t, r)
		switch req.Method {
		case "server/discover":
			writeJSONRPCError(w, req.ID, -32601, "legacy peer")
		case "initialize":
			writeJSONRPC(w, req.ID, initializeResultJSON(map[string]any{}))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		default:
			mu.Lock()
			listCalls++
			mu.Unlock()
			writeJSONRPCError(w, req.ID, -32601, "Method not found")
		}
	}))
	defer server.Close()

	client, err := Connect(context.Background(), server.URL+"/mcp", Options{})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer client.Close()

	if client.SupportsTools() || client.SupportsResources() || client.SupportsPrompts() {
		t.Errorf("capabilities reported for an empty capability set: %v", client.Capabilities())
	}

	tools, err := client.ListTools(context.Background())
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if tools.Items == nil || len(tools.Items) != 0 {
		t.Errorf("ListTools items = %#v, want an empty non-nil slice", tools.Items)
	}
	resources, err := client.ListResources(context.Background())
	if err != nil {
		t.Fatalf("ListResources: %v", err)
	}
	if resources.Items == nil || len(resources.Items) != 0 {
		t.Errorf("ListResources items = %#v, want an empty non-nil slice", resources.Items)
	}
	prompts, err := client.ListPrompts(context.Background())
	if err != nil {
		t.Fatalf("ListPrompts: %v", err)
	}
	if prompts.Items == nil || len(prompts.Items) != 0 {
		t.Errorf("ListPrompts items = %#v, want an empty non-nil slice", prompts.Items)
	}

	mu.Lock()
	defer mu.Unlock()
	if listCalls != 0 {
		t.Errorf("listCalls = %d, want 0 (no request for an unadvertised capability)", listCalls)
	}
}

// TestConcurrentListTools exercises the shared client from several goroutines and
// asserts that every request got its own id.
func TestConcurrentListTools(t *testing.T) {
	const workers = 16

	var (
		mu  sync.Mutex
		ids = map[string]int{}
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
			ids[string(req.ID)]++
			mu.Unlock()
			writeJSONRPC(w, req.ID, map[string]any{
				"tools": []map[string]any{{"name": "shared"}},
			})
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

	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tools, err := client.ListTools(context.Background())
			if err != nil {
				errs <- err
				return
			}
			if len(tools.Items) != 1 {
				errs <- fmt.Errorf("got %d tools, want 1", len(tools.Items))
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent ListTools: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(ids) != workers {
		t.Errorf("saw %d distinct request ids, want %d", len(ids), workers)
	}
	for id, count := range ids {
		if count != 1 {
			t.Errorf("request id %s used %d times", id, count)
		}
	}
}
