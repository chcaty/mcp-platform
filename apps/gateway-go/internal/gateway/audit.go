package gateway

import (
	"fmt"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/admission"
)

// auditAdmissionReject records a saturation rejection.
//
// Best effort, like every other non-essential write on this path: the verdict is
// the answer the caller needs, and an unwritable audit sink must not turn "busy,
// retry me" into an opaque internal error.
func (h *Handler) auditAdmissionReject(user *contracts.UserContext, requestID, serverID string, kind admission.Kind, verdict *admission.Verdict) {
	if h.audit == nil {
		return
	}
	message := fmt.Sprintf("MCP server %s is saturated (%d/%d in flight); retry in about %dms",
		serverID, verdict.InFlight, verdict.Capacity, verdict.RetryAfterMs)
	event := &contracts.AuditEvent{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		RequestID: requestID,
		Subject:   user.Subject,
		Username:  user.Username,
		Action:    "admission.reject",
		ServerID:  serverID,
		Target:    "tool.call",
		Detail:    fmt.Sprintf("kind=%s inFlight=%d capacity=%d", kind, verdict.InFlight, verdict.Capacity),
		Allowed:   false,
		Error:     message,
	}
	h.audit.Write(event)
}

func (h *Handler) auditWrite(requestID string, user *contracts.UserContext, action, target string, allowed bool, duration time.Duration, errMsg string) {
	h.auditWriteForServer(requestID, user, "", action, target, allowed, duration, errMsg)
}

func (h *Handler) auditWriteForServer(requestID string, user *contracts.UserContext, serverID, action, target string, allowed bool, duration time.Duration, errMsg string) {
	durMs := duration.Milliseconds()
	event := &contracts.AuditEvent{
		RequestID:  requestID,
		Subject:    user.Subject,
		Username:   user.Username,
		Action:     action,
		ServerID:   serverID,
		Target:     target,
		Allowed:    allowed,
		DurationMs: &durMs,
		Error:      errMsg,
	}
	if h.publication != nil {
		event.ServerID = h.publication.id
	}
	h.audit.Write(event)
}
