package gateway

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mcp-platform/gateway/internal/registry"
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
func (h *Handler) writeErrorData(w http.ResponseWriter, code int, message string, id any, data any) {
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

// Protocol errors carry actionable fields such as requiredCapabilities and
// resource-not-found details. Preserve them across the proxy boundary instead
// of turning every downstream rejection into an internal error.
func (h *Handler) writeDownstreamError(w http.ResponseWriter, err error, id any) {
	var rpcErr *registry.RPCError
	code, message := -32603, err.Error()
	var rawData json.RawMessage
	if errors.As(err, &rpcErr) {
		code, message, rawData = rpcErr.Code, rpcErr.Message, rpcErr.Data
	}
	var data any
	if len(rawData) > 0 {
		data = rawData
	}
	h.writeErrorData(w, code, message, id, data)
}

// --- JSON-RPC types ---

type jsonRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}
