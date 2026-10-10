package mcpconformance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestTasksWireFields(t *testing.T) {
	var created atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		defer request.Body.Close()
		var rpc struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.NewDecoder(request.Body).Decode(&rpc) != nil {
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		result := map[string]any{"resultType": "complete"}
		if rpc.Method == "tools/call" {
			result["resultType"] = "task"
			result["taskId"] = fmt.Sprintf("task-%d", created.Add(1))
			result["ttlMs"], result["pollIntervalMs"] = 60000, 100
		} else if rpc.Method == "tasks/get" {
			result["taskId"] = rpc.Params["taskId"]
			result["status"] = "completed"
			result["result"] = map[string]any{"content": []map[string]string{{"type": "text", "text": "done"}}}
		}
		writeJSON(writer, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}))
	defer server.Close()
	checks := RunTasksWireFields(context.Background(), server.URL, nil)
	if len(checks) != 3 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("check = %+v", check)
		}
	}
}
