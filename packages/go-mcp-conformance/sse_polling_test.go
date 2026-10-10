package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSSEPollingReconnect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodGet {
			if r.Header.Get("Last-Event-Id") != "event-1" {
				t.Errorf("Last-Event-Id = %q", r.Header.Get("Last-Event-Id"))
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("id: event-2\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"content\":[]}}\n\n"))
			return
		}
		var rpc struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&rpc)
		switch rpc.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "polling-session")
			writeJSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": map[string]any{"protocolVersion": "2025-11-25"}})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/call":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("id: event-1\nretry: 1000\ndata:\n\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	checks := RunSSEPolling(context.Background(), server.URL, "2025-11-25", nil)
	want := map[string]string{"server-sse-priming-event": "SUCCESS", "server-sse-retry-field": "SUCCESS", "server-sse-disconnect-resume": "SUCCESS"}
	for _, check := range checks {
		if expected, ok := want[check.ID]; ok {
			if check.Status != expected {
				t.Errorf("%s = %s, want %s: %+v", check.ID, check.Status, expected, check)
			}
			delete(want, check.ID)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing checks: %v; got %+v", want, checks)
	}
}
