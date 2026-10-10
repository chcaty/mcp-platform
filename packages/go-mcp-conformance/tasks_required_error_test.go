package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTasksRequiredTaskError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		defer request.Body.Close()
		var rpc struct {
			ID any `json:"id"`
		}
		_ = json.NewDecoder(request.Body).Decode(&rpc)
		writeJSON(writer, http.StatusBadRequest, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "error": map[string]any{
			"code": -32021, "message": "MissingRequiredClientCapability",
			"data": map[string]any{"requiredCapabilities": map[string]any{"extensions": map[string]any{tasksExtensionID: map[string]any{}}}},
		}})
	}))
	defer server.Close()
	checks := RunTasksRequiredTaskError(context.Background(), server.URL, nil)
	if len(checks) != 2 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("check = %+v", check)
		}
	}
}
