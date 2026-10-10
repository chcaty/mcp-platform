package mcpclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestExtensionsRemainLossless(t *testing.T) {
	capabilities := map[string]any{"extensions": map[string]any{
		"io.modelcontextprotocol/ui":    map[string]any{"mimeTypes": []any{"text/html;profile=mcp-app"}},
		"io.modelcontextprotocol/tasks": map[string]any{},
		"vendor/future":                 map[string]any{"revision": float64(9)},
	}}
	meta := map[string]any{
		"io.modelcontextprotocol/clientCapabilities": capabilities,
		"vendor/trace": map[string]any{"token": "trace"},
	}
	results := map[string]map[string]any{
		"tools/call": {"resultType": "task", "taskId": "task-1", "status": "working", "ttlMs": nil, "vendor/result": true},
		"resources/read": {"contents": []any{map[string]any{
			"uri": "ui://app/view.html", "mimeType": "text/html;profile=mcp-app",
			"text": "<html>app</html>", "_meta": map[string]any{"ui": map[string]any{"csp": map[string]any{"connectDomains": []any{"https://example.com"}}}},
		}}},
		"tasks/get":     {"taskId": "task-1", "status": "completed", "_meta": map[string]any{"vendor/result": "kept"}},
		"prompts/get":   {"messages": []any{}, "_meta": map[string]any{"vendor/result": "kept"}},
		"vendor/custom": {"content": []any{map[string]any{"type": "future-content", "payload": "opaque"}}},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage
			Method string
			Params map[string]any
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		switch req.Method {
		case "server/discover":
			writeJSONRPCError(w, req.ID, -32601, "legacy peer")
		case "initialize":
			if !reflect.DeepEqual(req.Params["capabilities"], capabilities) {
				t.Errorf("client capabilities changed: %#v", req.Params["capabilities"])
			}
			writeJSONRPC(w, req.ID, initializeResultJSON(capabilities))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		default:
			if !reflect.DeepEqual(req.Params["_meta"], meta) {
				t.Errorf("%s metadata changed: %#v", req.Method, req.Params["_meta"])
			}
			writeJSONRPC(w, req.ID, results[req.Method])
		}
	}))
	defer server.Close()
	client, err := Connect(t.Context(), server.URL, Options{Capabilities: capabilities})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if !reflect.DeepEqual(client.Capabilities(), capabilities) {
		t.Fatalf("server extension capabilities changed: %#v", client.Capabilities())
	}
	cases := []struct {
		method string
		call   func(context.Context) (map[string]any, error)
	}{
		{"tools/call", func(ctx context.Context) (map[string]any, error) {
			return client.CallToolWithMeta(ctx, "app", nil, meta)
		}},
		{"resources/read", func(ctx context.Context) (map[string]any, error) {
			return client.ReadResourceWithMeta(ctx, "ui://app/view.html", meta)
		}},
		{"prompts/get", func(ctx context.Context) (map[string]any, error) {
			return client.GetPromptWithMeta(ctx, "greet", nil, meta)
		}},
		{"tasks/get", func(ctx context.Context) (map[string]any, error) {
			raw, err := client.RawRequest(ctx, "tasks/get", map[string]any{"taskId": "task-1", "_meta": meta})
			var result map[string]any
			if err == nil {
				err = json.Unmarshal(raw, &result)
			}
			return result, err
		}},
		{"vendor/custom", func(ctx context.Context) (map[string]any, error) {
			raw, err := client.RawRequest(ctx, "vendor/custom", map[string]any{"_meta": meta})
			var result map[string]any
			if err == nil {
				err = json.Unmarshal(raw, &result)
			}
			return result, err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.method, func(t *testing.T) {
			got, err := tc.call(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, results[tc.method]) {
				t.Errorf("result = %#v, want %#v", got, results[tc.method])
			}
		})
	}
}

func TestSessionIDIsReusedAndReleased(t *testing.T) {
	deleted := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			if r.Header.Get("Mcp-Session-Id") != "session-1" {
				t.Error("DELETE lost session id")
			}
			deleted <- struct{}{}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		req := decodeRPCRequest(t, r)
		if req.Method == "server/discover" {
			writeJSONRPCError(w, req.ID, -32601, "legacy peer")
			return
		}
		if req.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "session-1")
			writeJSONRPC(w, req.ID, initializeResultJSON(map[string]any{}))
			return
		}
		if r.Header.Get("Mcp-Session-Id") != "session-1" {
			t.Errorf("%s lost session id", req.Method)
		}
		if r.Header.Get("Authorization") != "Bearer simulated-user" {
			t.Error("simulated identity was lost")
		}
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
		} else {
			writeJSONRPC(w, req.ID, map[string]any{})
		}
	}))
	defer server.Close()
	client, err := Connect(t.Context(), server.URL, Options{Headers: map[string]string{"Authorization": "Bearer simulated-user"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Ping(t.Context()); err != nil {
		t.Error(err)
	}
	if err := client.Close(); err != nil {
		t.Error(err)
	}
	if err := client.Close(); err != nil {
		t.Error(err)
	}
	select {
	case <-deleted:
	default:
		t.Error("session not released")
	}
	if err := client.Ping(t.Context()); err == nil {
		t.Error("closed client accepted a request")
	}
}
