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
	var deletes atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deletes.Add(1)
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
	if deletes.Load() != 1 {
		t.Fatalf("successful termination repeated DELETE %d times", deletes.Load())
	}
}

func TestSessionLifecycleReleasesSessionAfterInitializationFails(t *testing.T) {
	for _, tt := range []struct {
		name         string
		cancelCaller bool
	}{
		{name: "notification rejected"},
		{name: "caller canceled", cancelCaller: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var deleted atomic.Int64
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete {
					if r.Header.Get("Mcp-Session-Id") != "owned-session" || r.Header.Get("Mcp-Protocol-Version") != "2025-11-25" {
						t.Errorf("cleanup lost session identity or negotiated version: %v", r.Header)
					}
					deleted.Add(1)
					w.WriteHeader(http.StatusNoContent)
					return
				}
				var rpc struct {
					ID     any    `json:"id"`
					Method string `json:"method"`
				}
				if err := json.NewDecoder(r.Body).Decode(&rpc); err != nil {
					t.Error(err)
					return
				}
				if rpc.Method == "initialize" {
					w.Header().Set("Mcp-Session-Id", "owned-session")
					writeJSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": map[string]any{"protocolVersion": "2025-11-25"}})
					return
				}
				if tt.cancelCaller {
					cancel()
				}
				w.WriteHeader(http.StatusBadRequest)
			}))
			defer endpoint.Close()
			checks := RunSessionLifecycle(ctx, endpoint.URL, "2025-11-25", endpoint.Client())
			if len(checks) == 0 || checks[0].Status != "FAILURE" {
				t.Fatalf("rejected initialization was accepted: %+v", checks)
			}
			if deleted.Load() != 1 {
				t.Fatalf("created session leaked after initialization failed: DELETE count = %d", deleted.Load())
			}
		})
	}
}

func TestSessionLifecycleDoesNotRepeatUnsupportedDelete(t *testing.T) {
	var deletes atomic.Int64
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deletes.Add(1)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var rpc struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&rpc); err != nil {
			t.Error(err)
			return
		}
		if rpc.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "session-without-delete")
			writeJSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": map[string]any{"protocolVersion": "2025-11-25"}})
			return
		}
		if rpc.Method != "notifications/initialized" {
			t.Errorf("probe continued after DELETE was declined: %s", rpc.Method)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer endpoint.Close()
	checks := RunSessionLifecycle(t.Context(), endpoint.URL, "2025-11-25", endpoint.Client())
	if len(checks) != 3 || checks[1].Status != "SKIPPED" || checks[2].Status != "SKIPPED" {
		t.Fatalf("unsupported termination was not skipped: %+v", checks)
	}
	if deletes.Load() != 1 {
		t.Fatalf("unsupported DELETE repeated %d times", deletes.Load())
	}
}
