package control

import (
	"context"
	"net/http"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
)

// The fallback management actor is used only when the standalone account
// subsystem is intentionally disabled (mainly compatibility tests and reduced
// local deployments). It is not an MCP UserContext and is never forwarded to
// the Gateway.
const (
	apiConsoleSubject  = "platform-console"
	apiConsoleUsername = "platform-console"
)

// apiManagementIdentityView is the `/api/me` body. Deliberately keep this
// separate from contracts.UserContext: a Console login controls Manager
// administration, while an MCP user is supplied independently by the
// Playground credential and authenticated by the Gateway.
type apiManagementIdentityView struct {
	ID          string   `json:"id"`
	Username    string   `json:"username"`
	DisplayName string   `json:"displayName,omitempty"`
	Role        string   `json:"role"`
	MCPIDs      []string `json:"mcpIds"`
	CanManage   bool     `json:"canManage"`
}

// apiAudit returns the audit store. It is nil when the deployment runs without
// a database, in which case audit writes are skipped.
//
// ControlPlane deliberately does not export the audit store; this accessor
// keeps the audit endpoints inside the files this API owns instead of editing
// the aggregate.
func (p *ControlPlane) apiAudit() *database.AuditStore { return p.options.Audit }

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
func (api *ControlAPI) apiAuditWrite(ctx context.Context, r *http.Request, entry apiAuditEntry) {
	if api.plane == nil {
		return
	}
	store := api.plane.apiAudit()
	if store == nil {
		return
	}
	subject, username := apiConsoleSubject, apiConsoleUsername
	if account := api.currentAccount(r); account != nil {
		subject, username = account.ID, account.Username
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
		Authentication: apiManagementAuthentication(api.currentAccount(r) != nil),
	}
	if entry.Failure != nil {
		event.Error = entry.Failure.Error()
	}
	if err := store.Write(ctx, event); err != nil {
		api.logger.Debug("audit write failed", "action", entry.Action, "error", err)
	}
}

// apiManagementAuthentication records Manager session authentication. This is
// intentionally unrelated to the Playground's simulated MCP bearer token.
func apiManagementAuthentication(authenticated bool) *contracts.AuthenticationAudit {
	mode := "manager-disabled"
	if authenticated {
		mode = "manager-session"
	}
	return &contracts.AuthenticationAudit{
		Mode:                        mode,
		AuthorizationPresent:        false,
		BearerTokenPresent:          false,
		Result:                      "accepted",
		SignatureVerifiedByPlatform: false,
	}
}

// apiSystemAuthentication marks an internal control-plane action such as a
// pipeline completion. It represents neither a management account nor a
// simulated MCP user.
func apiSystemAuthentication() *contracts.AuthenticationAudit {
	return &contracts.AuthenticationAudit{Mode: "manager-system", Result: "accepted"}
}
