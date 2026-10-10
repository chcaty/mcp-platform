package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTasksMRTRComposition(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		defer request.Body.Close()
		var rpc struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(request.Body).Decode(&rpc)
		result := map[string]any{"resultType": "complete"}
		if rpc.Method == "tools/call" {
			if rpc.Params["inputResponses"] == nil {
				result["resultType"] = "input_required"
				result["requestState"] = "opaque-state"
				result["inputRequests"] = map[string]any{"confirm": map[string]any{"method": "elicitation/create", "params": map[string]any{}}}
			} else {
				result["resultType"], result["taskId"], result["status"] = "task", "composition-task", "working"
			}
		} else if rpc.Method == "tasks/get" {
			result["taskId"], result["status"] = "composition-task", "completed"
			result["result"] = map[string]any{"content": []map[string]string{{"type": "text", "text": "Hello Alice"}}}
		}
		writeJSON(writer, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}))
	defer server.Close()
	checks := RunTasksMRTRComposition(context.Background(), server.URL, nil)
	if len(checks) != 1 || checks[0].Status != "SUCCESS" {
		t.Fatalf("checks = %+v", checks)
	}
}
