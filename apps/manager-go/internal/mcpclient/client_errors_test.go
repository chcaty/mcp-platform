package mcpclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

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
