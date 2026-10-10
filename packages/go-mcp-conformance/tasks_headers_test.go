package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTasksRequestHeaders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		defer request.Body.Close()
		var rpc struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(request.Body).Decode(&rpc)
		errorCode := 0
		if request.Header.Get("Mcp-Method") != rpc.Method {
			errorCode = -32020
		}
		name := ""
		if rpc.Method == "tools/call" {
			name, _ = rpc.Params["name"].(string)
		}
		if rpc.Method == "tasks/get" {
			name, _ = rpc.Params["taskId"].(string)
		}
		if name != "" && request.Header.Get("Mcp-Name") != name {
			errorCode = -32020
		}
		if errorCode != 0 {
			writeJSON(writer, http.StatusBadRequest, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "error": map[string]any{"code": errorCode, "message": "HeaderMismatch"}})
			return
		}
		result := map[string]any{"resultType": "complete"}
		switch rpc.Method {
		case "tools/call":
			if rpc.Params["name"] == "slow_compute" {
				result["resultType"], result["taskId"] = "task", "task-headers"
			} else {
				result["content"] = []map[string]string{{"type": "text", "text": "Hello, sep-2243!"}}
			}
		case "tasks/get":
			result["taskId"], result["status"] = rpc.Params["taskId"], "working"
		}
		writeJSON(writer, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}))
	defer server.Close()
	checks := RunTasksRequestHeaders(context.Background(), server.URL, nil)
	if len(checks) != 4 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("check = %+v", check)
		}
	}
}
