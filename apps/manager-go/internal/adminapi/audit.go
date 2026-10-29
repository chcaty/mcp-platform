package adminapi

import (
	"context"
	"net/http"
	"time"

	"github.com/mcp-platform/contracts"
)

// Console audit uses a stable operator label; model actions carry the code ID.
// Neither is a downstream MCP UserContext.
const (
	apiConsoleSubject  = "platform-console"
	apiConsoleUsername = "platform-console"
)

// apiAuditEntry is one control-plane action to record.
type apiAuditEntry struct {
	// Action is the dotted action name, e.g. "deployment.deploy".
	Action string
	// ServerID is the server the action targeted, when it names one.
	ServerID string
	// Target is the free-form target description.
	Target string
	// Detail carries extra context (the server-delete purge summary).
	Detail string
	// Failure is non-nil when the action failed.
	Failure error
}

// apiAuditWrite records one audit event. Audit is best effort: a deployment
// without a database has no audit store, and a store failure must not fail the
// operation the operator actually asked for.
func (api *API) apiAuditWrite(ctx context.Context, r *http.Request, entry apiAuditEntry) {
	if api.plane == nil {
		return
	}
	store := api.audit
	if store == nil {
		return
	}
	subject, username := apiConsoleSubject, apiConsoleUsername
	if grant := managementGrant(r); grant != nil {
		subject, username = grant.ID, grant.Name
	}
	event := &contracts.AuditEvent{
		Timestamp:      time.Now().UTC().Format(time.RFC3339),
		RequestID:      apiRequestID(r),
		Subject:        subject,
		Username:       username,
		Action:         entry.Action,
		ServerID:       entry.ServerID,
		Target:         entry.Target,
		Detail:         entry.Detail,
		Allowed:        entry.Failure == nil,
		Authentication: apiManagementAuthentication(managementGrant(r) != nil),
	}
	if entry.Failure != nil {
		event.Error = entry.Failure.Error()
	}
	if err := store.Write(ctx, event); err != nil {
		api.logger.Debug("audit write failed", "action", entry.Action, "error", err)
	}
}

// apiManagementAuthentication distinguishes model credentials from the trusted
// Console entrypoint. This is
// intentionally unrelated to the Playground's simulated MCP bearer token.
func apiManagementAuthentication(authenticated bool) *contracts.AuthenticationAudit {
	mode := "console-entrypoint"
	if authenticated {
		mode = "management-authorization-code"
	}
	return &contracts.AuthenticationAudit{
		Mode:                        mode,
		AuthorizationPresent:        authenticated,
		BearerTokenPresent:          authenticated,
		Result:                      "accepted",
		SignatureVerifiedByPlatform: false,
	}
}
