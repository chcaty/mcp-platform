package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMRTRMultiRoundStateEvolves(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var rpc struct {
			ID     int            `json:"id"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(request.Body).Decode(&rpc)
		result := map[string]any{}
		switch rpc.Params["requestState"] {
		case nil:
			result = map[string]any{"resultType": "input_required", "requestState": "step-1", "inputRequests": map[string]any{"step1": map[string]any{"method": "elicitation/create"}}}
		case "step-1":
			result = map[string]any{"resultType": "input_required", "requestState": "step-2", "inputRequests": map[string]any{"step2": map[string]any{"method": "elicitation/create"}}}
		case "step-2":
			result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "done"}}}
		default:
			t.Errorf("state = %v", rpc.Params["requestState"])
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}))
	defer server.Close()
	checks := RunMRTRMultiRound(context.Background(), server.URL, "2026-07-28", server.Client())
	if len(checks) != 3 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("check = %+v", check)
		}
	}
}
