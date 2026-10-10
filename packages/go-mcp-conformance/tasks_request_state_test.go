package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTasksRequestStateRemoval(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		defer request.Body.Close()
		var rpc struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(request.Body).Decode(&rpc)
		result := map[string]any{"resultType": "complete"}
		switch rpc.Method {
		case "tools/call":
			result["resultType"], result["taskId"] = "task", "fixture-task"
		case "tasks/get":
			result["taskId"], result["status"] = "fixture-task", "working"
		}
		writeJSON(writer, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}))
	defer server.Close()
	checks := RunTasksRequestStateRemoval(context.Background(), server.URL, nil)
	if len(checks) != 2 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("check = %+v", check)
		}
	}
}
