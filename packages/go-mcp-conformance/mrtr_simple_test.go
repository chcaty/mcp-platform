package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMRTRSimpleScenarios(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var rpc struct {
			ID     int            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(request.Body).Decode(&rpc)
		result := map[string]any{}
		switch rpc.Method {
		case "tools/call":
			result = map[string]any{"resultType": "input_required", "inputRequests": map[string]any{"user_name": map[string]any{"method": "elicitation/create"}}}
		case "prompts/get":
			if rpc.Params["inputResponses"] == nil {
				result = map[string]any{"resultType": "input_required", "inputRequests": map[string]any{"user_context": map[string]any{"method": "elicitation/create"}}}
			} else {
				result = map[string]any{"messages": []any{map[string]any{"role": "user", "content": map[string]any{"type": "text", "text": "done"}}}}
			}
		case "tools/list":
			result = map[string]any{"tools": []any{}}
		case "prompts/list":
			result = map[string]any{"prompts": []any{}}
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}))
	defer server.Close()
	ctx := context.Background()
	checks := []Check{RunMRTRMissingResponse(ctx, server.URL, "2026-07-28", server.Client()), RunMRTRResultType(ctx, server.URL, "2026-07-28", server.Client()), RunMRTRUnsupportedMethods(ctx, server.URL, "2026-07-28", server.Client())}
	checks = append(checks, RunMRTRNonTool(ctx, server.URL, "2026-07-28", server.Client())...)
	if len(checks) != 5 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("check = %+v", check)
		}
	}
}
