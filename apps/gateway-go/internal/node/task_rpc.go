package node

import (
	"encoding/json"
	"time"

	"github.com/mcp-platform/contracts"
)

func (n *Node) auditTask(requestID string, user *contracts.UserContext, action, serverID string, allowed bool, duration time.Duration, errMsg string) {
	durMs := duration.Milliseconds()
	n.auditWriter.Write(&contracts.AuditEvent{
		RequestID:  requestID,
		Subject:    user.Subject,
		Username:   user.Username,
		Action:     action,
		ServerID:   serverID,
		Target:     "task",
		Allowed:    allowed,
		DurationMs: &durMs,
		Error:      errMsg,
	})
}

// --- JSON-RPC marshalling ---

func marshalRPCResult(id any, result any) []byte {
	resp := map[string]any{"jsonrpc": "2.0", "id": id, "result": result}
	data, _ := json.Marshal(resp)
	return data
}

func marshalRPCError(id any, code int, message string) []byte {
	return marshalRPCErrorData(id, code, message, nil)
}

func marshalRPCErrorData(id any, code int, message string, errorData any) []byte {
	rpcError := map[string]any{"code": code, "message": message}
	if errorData != nil {
		rpcError["data"] = errorData
	}
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   rpcError,
	}
	data, _ := json.Marshal(resp)
	return data
}
