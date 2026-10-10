package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMRTRNegativeScenarios(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var rpc struct {
			ID     int            `json:"id"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(request.Body).Decode(&rpc)
		tool, _ := rpc.Params["name"].(string)
		writer.Header().Set("Content-Type", "application/json")
		if tool == "test_input_required_result_tampered_state" && rpc.Params["inputResponses"] != nil {
			_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "error": map[string]any{"code": -32602, "message": "invalid state"}})
			return
		}
		if tool == "test_input_required_result_elicitation" {
			if inputs, ok := rpc.Params["inputResponses"].(map[string]any); ok && inputs["user_name"] != nil {
				if _, valid := inputs["user_name"].(map[string]any); valid {
					_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": "Hello"}}}})
					return
				}
			}
		}
		requests := map[string]any{"user_name": map[string]any{"method": "elicitation/create"}}
		if tool == "test_input_required_result_capabilities" {
			meta := rpc.Params["_meta"].(map[string]any)
			caps := meta["io.modelcontextprotocol/clientCapabilities"].(map[string]any)
			if caps["elicitation"] != nil {
				t.Error("unexpected elicitation capability")
			}
			requests = map[string]any{"greeting": map[string]any{"method": "sampling/createMessage"}}
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": map[string]any{"resultType": "input_required", "requestState": "signed-state", "inputRequests": requests}})
	}))
	defer server.Close()
	ctx := context.Background()
	checks := []Check{RunMRTRTamperedState(ctx, server.URL, "2026-07-28", server.Client()), RunMRTRCapability(ctx, server.URL, "2026-07-28", server.Client()), RunMRTRExtraParams(ctx, server.URL, "2026-07-28", server.Client())}
	checks = append(checks, RunMRTRValidateInput(ctx, server.URL, "2026-07-28", server.Client())...)
	if len(checks) != 5 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("check = %+v", check)
		}
	}
}
