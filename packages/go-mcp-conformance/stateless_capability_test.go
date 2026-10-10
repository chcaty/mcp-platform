package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStatelessCapabilityRequiresStructuredSamplingError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var rpc struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(request.Body).Decode(&rpc)
		writer.Header().Set("Content-Type", "application/json")
		if rpc.Method == "tools/list" {
			_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": map[string]any{"tools": []map[string]any{{"name": "test_missing_capability"}}}})
			return
		}
		writer.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "error": map[string]any{"code": -32021, "message": "missing sampling", "data": map[string]any{"requiredCapabilities": map[string]any{"sampling": map[string]any{}}}}})
	}))
	defer server.Close()
	checks := RunStatelessCapability(context.Background(), server.URL, "2026-07-28", server.Client())
	if len(checks) != 2 || checks[0].Status != "SUCCESS" || checks[1].Status != "SUCCESS" {
		t.Fatalf("checks = %+v", checks)
	}
}
