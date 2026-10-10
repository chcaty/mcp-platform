package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTasksCapabilityNegotiation(t *testing.T) {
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
		meta := objectField(rpc.Params, "_meta")
		caps := objectField(meta, "io.modelcontextprotocol/clientCapabilities")
		exts := objectField(caps, "extensions")
		_, enabled := exts[tasksExtensionID]
		response := map[string]any{"jsonrpc": "2.0", "id": rpc.ID}
		if strings.HasPrefix(rpc.Method, "tasks/") && !enabled {
			response["error"] = map[string]any{"code": -32021, "message": "MissingRequiredClientCapability"}
		} else {
			result := map[string]any{"resultType": "complete"}
			switch rpc.Method {
			case "server/discover":
				result["capabilities"] = map[string]any{"extensions": map[string]any{tasksExtensionID: map[string]any{}}}
			case "tools/call":
				if enabled {
					result["resultType"], result["taskId"] = "task", "fixture-task"
				} else {
					result["content"] = []map[string]string{{"type": "text", "text": "done"}}
				}
			}
			response["result"] = result
		}
		writeJSON(writer, http.StatusOK, response)
	}))
	defer server.Close()
	checks := RunTasksCapabilityNegotiation(context.Background(), server.URL, nil)
	if len(checks) != 4 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("check = %+v", check)
		}
	}
}
