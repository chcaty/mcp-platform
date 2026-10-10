package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMRTRBasicTwoRoundTrip(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var rpc struct {
			ID     int            `json:"id"`
			Params map[string]any `json:"params"`
		}
		if err := json.NewDecoder(request.Body).Decode(&rpc); err != nil {
			t.Error(err)
			return
		}
		tool, _ := rpc.Params["name"].(string)
		key, method := "", ""
		switch tool {
		case "test_input_required_result_elicitation":
			key, method = "user_name", "elicitation/create"
		case "test_input_required_result_sampling":
			key, method = "capital_question", "sampling/createMessage"
		case "test_input_required_result_list_roots":
			key, method = "client_roots", "roots/list"
		default:
			t.Errorf("unknown tool %q", tool)
		}
		result := map[string]any{}
		if rpc.Params["inputResponses"] == nil {
			result = map[string]any{"resultType": "input_required", "requestState": "state-1", "inputRequests": map[string]any{key: map[string]any{"method": method, "params": map[string]any{}}}}
		} else {
			if rpc.Params["requestState"] != "state-1" {
				t.Errorf("requestState = %v", rpc.Params["requestState"])
			}
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": "done"}}}
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}))
	defer server.Close()
	checks := RunMRTRBasic(context.Background(), server.URL, "2026-07-28", server.Client())
	if len(checks) != 6 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("check = %+v", check)
		}
	}
}
