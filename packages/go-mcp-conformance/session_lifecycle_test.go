package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestSessionLifecycleTermination(t *testing.T) {
	var terminated atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			terminated.Store(true)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var rpc struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&rpc)
		if rpc.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "session-1")
			writeJSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": map[string]any{"protocolVersion": "2025-11-25"}})
			return
		}
		if terminated.Load() {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if rpc.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	checks := RunSessionLifecycle(context.Background(), server.URL, "2025-11-25", nil)
	if len(checks) != 3 {
		t.Fatalf("checks = %d: %+v", len(checks), checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" {
			t.Errorf("check = %+v", check)
		}
	}
}
