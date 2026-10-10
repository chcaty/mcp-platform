package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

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
			writeJSONBody(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"_meta": meta}})
		}
	}))
	defer server.Close()
	registry := NewRegistry(RegistryOptions{GatewayBaseURL: server.URL, BearerToken: "management-must-not-leak"})
	registry.store(&registryEntry{snapshot: ServerSnapshot{ID: "app", Status: ServerConnected, GatewayURL: server.URL + "/mcp/app"}})
	request := PlaygroundRequest{
		ServerID: "app", ToolName: "app-tool", URI: "ui://app/view.html", PromptName: "greet",
		Meta: meta, SimulatedUser: SimulatedUserCredential{Authorization: "Bearer simulated-user"}, RequestID: "request-1",
	}
	for _, tc := range []struct {
		name string
		call func(context.Context, PlaygroundRequest) (any, error)
	}{{"tool", registry.CallTool}, {"resource", registry.ReadResource}, {"prompt", registry.GetPrompt}} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.call(t.Context(), request); err != nil {
				t.Fatal(err)
			}
		})
	}
}
