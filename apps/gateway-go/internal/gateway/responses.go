package gateway

import (
	"encoding/json"
	"net/http"
)

func (h *Handler) writeResult(w http.ResponseWriter, id any, result any) {
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

func (h *Handler) writeError(w http.ResponseWriter, code int, message string, id any) {
	h.writeErrorData(w, code, message, id, nil)
}

// writeErrorData writes an error with the structured `data` a caller acts on.
//
// A saturation rejection is deliberately a *retryable* one: the caller (or the
// agent driving it) can act on `data.retryable`/`data.retryAfterMs`, whereas a
// bare error looks like a platform fault and tends to be retried blindly or
// reported as a failure.
func (h *Handler) writeErrorData(w http.ResponseWriter, code int, message string, id any, data map[string]any) {
	payload := map[string]any{
		"code":    code,
		"message": message,
	}
	if data != nil {
		payload["data"] = data
	}
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   payload,
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

// --- JSON-RPC types ---

type jsonRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}
