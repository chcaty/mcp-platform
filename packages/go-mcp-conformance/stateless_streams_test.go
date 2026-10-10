package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStatelessStreamsAndSubscriptions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var rpc struct {
			ID     int            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(request.Body).Decode(&rpc)
		if rpc.Method == "subscriptions/listen" {
			writer.Header().Set("Content-Type", "text/event-stream")
			_, _ = writer.Write([]byte("data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/subscriptions/acknowledged\",\"params\":{\"_meta\":{\"io.modelcontextprotocol/subscriptionId\":\"sub-1\"}}}\n\n"))
			if filter := rpc.Params["notifications"].(map[string]any); filter["toolsListChanged"] == true {
				_, _ = writer.Write([]byte("data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/tools/list_changed\",\"params\":{\"_meta\":{\"io.modelcontextprotocol/subscriptionId\":\"sub-1\"}}}\n\n"))
			} else {
				_, _ = writer.Write([]byte("data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/prompts/list_changed\",\"params\":{\"_meta\":{\"io.modelcontextprotocol/subscriptionId\":\"sub-1\"}}}\n\n"))
			}
			return
		}
		if rpc.Method == "tools/call" {
			name, _ := rpc.Params["name"].(string)
			writer.Header().Set("Content-Type", "text/event-stream")
			if name == "test_streaming_elicitation" || name == "test_logging_tool" {
				_, _ = writer.Write([]byte("data: {\"jsonrpc\":\"2.0\",\"id\":900,\"result\":{\"content\":[]}}\n\n"))
			} else {
				_, _ = writer.Write([]byte("data: {\"jsonrpc\":\"2.0\",\"id\":911,\"result\":{\"content\":[]}}\n\n"))
			}
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		result := map[string]any{}
		if rpc.Method == "server/discover" {
			result = map[string]any{"supportedVersions": []string{"2026-07-28"}, "capabilities": map[string]any{"tools": map[string]any{"listChanged": true}, "prompts": map[string]any{"listChanged": true}}}
		}
		if rpc.Method == "tools/list" {
			result = map[string]any{"tools": []map[string]any{{"name": "test_streaming_elicitation"}, {"name": "test_logging_tool"}}}
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}))
	defer server.Close()
	checks := RunStatelessResponseStreams(context.Background(), server.URL, "2026-07-28", server.Client())
	checks = append(checks, RunStatelessSubscriptions(context.Background(), server.URL, "2026-07-28", server.Client())...)
	if len(checks) != 7 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("check = %+v", check)
		}
	}
}
