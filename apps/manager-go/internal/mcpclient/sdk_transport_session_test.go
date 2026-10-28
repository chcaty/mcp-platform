package mcpclient

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSessionIDIsReusedAndReleased(t *testing.T) {
	deleted := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			if r.Header.Get("Mcp-Session-Id") != "session-1" {
				t.Error("DELETE lost session id")
			}
			deleted <- struct{}{}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		req := decodeRPCRequest(t, r)
		if req.Method == "server/discover" {
			writeJSONRPCError(w, req.ID, -32601, "legacy peer")
			return
		}
		if req.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "session-1")
			writeJSONRPC(w, req.ID, initializeResultJSON(map[string]any{}))
			return
		}
		if r.Header.Get("Mcp-Session-Id") != "session-1" {
			t.Errorf("%s lost session id", req.Method)
		}
		if r.Header.Get("Authorization") != "Bearer simulated-user" {
			t.Error("simulated identity was lost")
		}
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
		} else {
			writeJSONRPC(w, req.ID, map[string]any{})
		}
	}))
	defer server.Close()
	client, err := Connect(t.Context(), server.URL, Options{Headers: map[string]string{"Authorization": "Bearer simulated-user"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Ping(t.Context()); err != nil {
		t.Error(err)
	}
	if err := client.Close(); err != nil {
		t.Error(err)
	}
	if err := client.Close(); err != nil {
		t.Error(err)
	}
	select {
	case <-deleted:
	default:
		t.Error("session not released")
	}
	if err := client.Ping(t.Context()); err == nil {
		t.Error("closed client accepted a request")
	}
}
