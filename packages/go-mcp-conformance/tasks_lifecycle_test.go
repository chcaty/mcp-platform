package mcpconformance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestTasksLifecycle(t *testing.T) {
	var mu sync.Mutex
	next := 0
	tasks := map[string]string{}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		defer request.Body.Close()
		var rpc struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(request.Body).Decode(&rpc)
		result := map[string]any{"resultType": "complete"}
		mu.Lock()
		switch rpc.Method {
		case "tools/call":
			name, _ := rpc.Params["name"].(string)
			if name == "greet" {
				result["content"] = []map[string]string{{"type": "text", "text": "Hello, World!"}}
			} else {
				next++
				id := fmt.Sprintf("task-%d", next)
				tasks[id] = name
				result["resultType"], result["taskId"], result["status"] = "task", id, "working"
				result["createdAt"], result["lastUpdatedAt"], result["ttlMs"] = time.Now().UTC().Format(time.RFC3339Nano), time.Now().UTC().Format(time.RFC3339Nano), 60000
			}
		case "tasks/get":
			id, _ := rpc.Params["taskId"].(string)
			name := tasks[id]
			result["taskId"] = id
			if name == "cancelled" {
				result["status"] = "cancelled"
			} else if name == "protocol_error_job" {
				result["status"] = "failed"
				result["error"] = map[string]any{"code": -32603, "message": "internal"}
			} else {
				result["status"] = "completed"
				toolResult := map[string]any{"content": []map[string]string{{"type": "text", "text": "done"}}}
				if name == "failing_job" {
					toolResult["isError"] = true
				}
				result["result"] = toolResult
			}
		case "tasks/cancel":
			id, _ := rpc.Params["taskId"].(string)
			if tasks[id] == "slow_compute" {
				tasks[id] = "cancelled"
			}
		}
		mu.Unlock()
		writeJSON(writer, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}))
	defer server.Close()
	checks := RunTasksLifecycle(context.Background(), server.URL, nil)
	if len(checks) != 8 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("check = %+v", check)
		}
	}
}
