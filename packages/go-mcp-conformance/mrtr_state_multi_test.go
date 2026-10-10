package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMRTRStateAndMultipleInputs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var rpc struct {
			ID     int            `json:"id"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(request.Body).Decode(&rpc)
		tool, _ := rpc.Params["name"].(string)
		result := map[string]any{}
		if rpc.Params["inputResponses"] == nil {
			requests := map[string]any{"confirm": map[string]any{"method": "elicitation/create"}}
			if tool == "test_input_required_result_multiple_inputs" {
				requests = map[string]any{"user_name": map[string]any{"method": "elicitation/create"}, "greeting": map[string]any{"method": "sampling/createMessage"}, "client_roots": map[string]any{"method": "roots/list"}}
			}
			result = map[string]any{"resultType": "input_required", "requestState": "state-1", "inputRequests": requests}
		} else {
			if rpc.Params["requestState"] != "state-1" {
				t.Errorf("state = %v", rpc.Params["requestState"])
			}
			result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "state-ok"}}}
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}))
	defer server.Close()
	for _, checks := range [][]Check{RunMRTRState(context.Background(), server.URL, "2026-07-28", server.Client()), RunMRTRMultipleInputs(context.Background(), server.URL, "2026-07-28", server.Client())} {
		if len(checks) != 2 {
			t.Fatalf("checks = %+v", checks)
		}
		for _, check := range checks {
			if check.Status != "SUCCESS" {
				t.Errorf("check = %+v", check)
			}
		}
	}
}
