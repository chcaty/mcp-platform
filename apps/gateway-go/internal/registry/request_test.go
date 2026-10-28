package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRawRequestForwardsAndReturnsResult(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	r := New()
	if err := r.Reload(context.Background(), "srv", RouteConfig{
		URL:       fake.srv.URL,
		Transport: "http",
		Headers:   map[string]string{"X-Auth": "abc"},
		Enabled:   true,
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	result, err := r.RawRequest(context.Background(), "srv", "", "tools/call",
		map[string]any{"name": "echo"}, 7)
	if err != nil {
		t.Fatalf("RawRequest: %v", err)
	}
	m, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("result = %#v, want object", result)
	}
	content, _ := m["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("content = %#v", m["content"])
	}

	// The downstream must see the exact id, method, params and headers.
	var call *capturedRequest
	for _, req := range fake.requestsFor("tools/call") {
		r := req
		call = &r
	}
	if call == nil {
		t.Fatal("tools/call not received downstream")
	}
	if call.ID.(float64) != 7 {
		t.Fatalf("id = %v, want 7", call.ID)
	}
	if call.Params["name"] != "echo" {
		t.Fatalf("params = %+v", call.Params)
	}
	if call.Headers.Get("X-Auth") != "abc" {
		t.Fatalf("header not forwarded: %q", call.Headers.Get("X-Auth"))
	}
}

func TestRawRequestDownstreamRPCError(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	fake.setRPCOverride(func(method string, id any, params map[string]any) (any, *jsonRPCError, string) {
		if method == "tools/call" {
			return nil, &jsonRPCError{Code: -32001, Message: "boom"}, ""
		}
		return nil, nil, ""
	})
	r := New()
	if err := r.Reload(context.Background(), "srv", RouteConfig{URL: fake.srv.URL, Transport: "http", Enabled: true}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	_, err := r.RawRequest(context.Background(), "srv", "", "tools/call", nil, 1)
	if err == nil {
		t.Fatal("expected downstream error")
	}
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) {
		t.Fatalf("error type = %T, want *RPCError", err)
	}
	if rpcErr.Code != -32001 || rpcErr.Message != "boom" {
		t.Fatalf("RPCError = %+v", rpcErr)
	}
	if !strings.Contains(rpcErr.Error(), "-32001") || !strings.Contains(rpcErr.Error(), "boom") {
		t.Fatalf("RPCError.Error() = %q", rpcErr.Error())
	}
}

func TestRawRequestSSEResponse(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	// Some MCP servers answer with a single-event SSE stream instead of JSON.
	fake.setRPCOverride(func(method string, id any, params map[string]any) (any, *jsonRPCError, string) {
		if method == "tools/call" {
			payload, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0", "id": id,
				"result": map[string]any{"content": []any{map[string]any{"type": "text", "text": "sse"}}},
			})
			return nil, nil, "event: message\ndata: " + string(payload) + "\n\n"
		}
		return nil, nil, ""
	})
	r := New()
	if err := r.Reload(context.Background(), "srv", RouteConfig{URL: fake.srv.URL, Transport: "http", Enabled: true}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	result, err := r.RawRequest(context.Background(), "srv", "", "tools/call", nil, 3)
	if err != nil {
		t.Fatalf("RawRequest: %v", err)
	}
	m := result.(map[string]any)
	if m["content"] == nil {
		t.Fatalf("SSE result not parsed: %#v", result)
	}
}

func TestRawRequestRoutingErrors(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	r := New()
	if err := r.Reload(context.Background(), "srv", RouteConfig{URL: fake.srv.URL, Transport: "http", Enabled: true}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	if _, err := r.RawRequest(context.Background(), "missing", "", "tools/list", nil, 1); err == nil ||
		!strings.Contains(err.Error(), "unknown server") {
		t.Fatalf("unknown server error = %v", err)
	}
	if _, err := r.RawRequest(context.Background(), "missing", "pod", "tools/list", nil, 1); err == nil {
		t.Fatal("expected error for unknown server with pod")
	}
}

func TestRawRequestUnparseableBody(t *testing.T) {
	t.Parallel()
	// Intercept at the transport level: answer with garbage that is neither
	// JSON nor SSE.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, "this is not json and not SSE")
	}))
	t.Cleanup(srv.Close)

	r := New()
	// A 200 whose body is not an initialize result is not a connection: the
	// handshake result is parsed, exactly as the TypeScript client does, so the
	// server never reaches "connected" and later calls cannot be attempted.
	err := r.Reload(context.Background(), "srv", RouteConfig{URL: srv.URL, Transport: "http", Enabled: true})
	if err == nil || !strings.Contains(err.Error(), "not an MCP handshake") {
		t.Fatalf("Reload error = %v, want a handshake failure", err)
	}
	snapshot := r.Get("srv")
	if snapshot == nil || snapshot.Status == StatusConnected {
		t.Fatalf("snapshot = %+v, want a non-connected status", snapshot)
	}
}
