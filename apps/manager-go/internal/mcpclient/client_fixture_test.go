package mcpclient

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

// --- test helpers ---

// rpcRequest is the subset of a JSON-RPC request the test servers inspect.
type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		Cursor string `json:"cursor"`
	} `json:"params"`
}

func decodeRPCRequest(t *testing.T, r *http.Request) rpcRequest {
	t.Helper()
	var req rpcRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		t.Errorf("decode request: %v", err)
	}
	return req
}

// initializeResultJSON is the handshake result every test server returns.
func initializeResultJSON(capabilities map[string]any) map[string]any {
	return map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    capabilities,
		"serverInfo":      map[string]any{"name": "test-gateway", "version": "1.0.0"},
	}
}

func writeJSONRPC(w http.ResponseWriter, id json.RawMessage, result any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
}

func writeJSONRPCError(w http.ResponseWriter, id json.RawMessage, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": message},
	})
}

// writeSSE writes each frame as its own SSE event.
func writeSSE(w http.ResponseWriter, frames ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	for _, frame := range frames {
		fmt.Fprintf(w, "data: %s\n\n", frame)
	}
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}

// otherID returns a request id different from id.
func otherID(id json.RawMessage) string {
	if string(id) == "1" {
		return "2"
	}
	return "1"
}
