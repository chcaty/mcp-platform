package registry

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/mcp-platform/manager/internal/mcp/playground"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
)

func writeJSONBody(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func TestPlaygroundForwardsMetadataAsSimulatedUser(t *testing.T) {
	meta := map[string]any{"vendor/trace": "kept", "ui": map[string]any{"resourceUri": "ui://app/view.html"}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer simulated-user" || r.Header.Get("X-Request-ID") != "request-1" {
			t.Errorf("Playground lost simulated identity or correlation headers: %v", r.Header)
		}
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
			writeJSONBody(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "legacy peer"}})
		case "initialize":
			writeJSONBody(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
				"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "serverInfo": map[string]any{"name": "gateway", "version": "1"},
			}})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		default:
			if !reflect.DeepEqual(req.Params["_meta"], meta) {
				t.Errorf("%s metadata = %#v, want %#v", req.Method, req.Params["_meta"], meta)
			}
			if req.Method == "prompts/get" {
				want := map[string]any{"count": float64(2), "options": map[string]any{"brief": true}}
				if !reflect.DeepEqual(req.Params["arguments"], want) {
					t.Errorf("prompt arguments = %#v, want %#v", req.Params["arguments"], want)
				}
			}
			writeJSONBody(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"_meta": meta}})
		}
	}))
	defer server.Close()
	registry := New(Options{GatewayBaseURL: server.URL, BearerToken: "management-must-not-leak"})
	registry.store(&registryEntry{snapshot: mcpstate.ServerSnapshot{ID: "app", Status: mcpstate.ServerConnected, GatewayURL: server.URL + "/mcp/app"}})
	request := playground.Request{
		ServerID: "app", ToolName: "app-tool", URI: "ui://app/view.html", PromptName: "greet",
		Meta: meta, SimulatedUser: playground.Credential{Authorization: "Bearer simulated-user"}, RequestID: "request-1",
		PromptArguments: map[string]any{"count": 2, "options": map[string]any{"brief": true}},
	}
	service := playground.New(registry)
	for _, tc := range []struct {
		name string
		call func(context.Context, playground.Request) (any, error)
	}{{"tool", service.CallTool}, {"resource", service.ReadResource}, {"prompt", service.GetPrompt}} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.call(t.Context(), request); err != nil {
				t.Fatal(err)
			}
		})
	}
}
