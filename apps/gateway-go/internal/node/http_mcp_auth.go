package node

import (
	"net/http"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/identity"
	"github.com/mcp-platform/gateway/internal/audit"
	"github.com/mcp-platform/gateway/internal/auth"
)

// admitMCP authenticates and rate-limits one MCP request before route lookup.
// It writes the rejection and audit event at this boundary, so callers cannot
// accidentally forward a request with no established identity.
func (n *Node) admitMCP(w http.ResponseWriter, r *http.Request, authenticator *identity.Authenticator, requestID string, body []byte) (*contracts.UserContext, bool, bool) {
	path := r.URL.Path
	var user *contracts.UserContext
	var internalManager bool
	authHeader := r.Header.Get("Authorization")
	bearerToken := extractBearer(authHeader)

	if n.cfg.ManagerToken != "" && bearerToken == n.cfg.ManagerToken {
		internalManager = true
		manager := identity.ManagerIdentity
		user = &manager
	} else {
		// GoodCrew carries its Keycloak access token in the MCP request
		// metadata, so the body is inspected even when the header is present:
		// the two must agree, and the authenticator is what decides that.
		goodcrewToken := ""
		if len(body) > 0 {
			token, err := auth.GoodCrewTokenFromMCPBody(body)
			if err != nil {
				n.rejectUnauthenticated(w, r, requestID, path)
				return nil, false, false
			}
			goodcrewToken = token
		}
		if (n.cfg.AuthMode == "keycloak" || n.cfg.AuthMode == "") && !n.cfg.DevAuth && (authHeader != "" || goodcrewToken != "" || n.cfg.OAuthResourceURL != "") {
			var status int
			var challenge string
			user, status, challenge = n.authenticateBearer(r, authenticator, goodcrewToken)
			if status != http.StatusOK {
				n.rejectAuthentication(w, r, requestID, path, status, challenge)
				return nil, false, false
			}
		} else {
			result, err := authenticator.Authenticate(r.Context(), authHeader, goodcrewToken)
			if err != nil {
				n.rejectUnauthenticated(w, r, requestID, path)
				return nil, false, false
			}
			user = result.User
		}
	}

	if !internalManager && n.limiter != nil && !n.limiter.Allow(user.Subject) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "Rate limit exceeded"})
		n.auditWriter.Write(&contracts.AuditEvent{
			RequestID: requestID,
			Subject:   user.Subject,
			Username:  user.Username,
			Action:    "rate.limit",
			Allowed:   false,
		})
		return nil, false, false
	}

	n.auditWriter.Write(&contracts.AuditEvent{
		RequestID: requestID,
		Subject:   user.Subject,
		Username:  user.Username,
		Action:    "request.authentication",
		Allowed:   true,
		Request: &contracts.AuditRequestInfo{
			Method:  r.Method,
			Path:    path,
			Headers: audit.RedactHeaders(flattenHeaders(r.Header)),
		},
	})
	return user, internalManager, true
}
