package node

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/identity"
	"github.com/mcp-platform/gateway/internal/audit"
	"github.com/mcp-platform/gateway/internal/auth"
	"github.com/mcp-platform/gateway/internal/registry"
)

// handler builds the HTTP routing table.
//
// The standalone surfaces are registered as explicit patterns so each path is
// declared once, here, instead of being recovered from a chain of
// `if path == ...` while serving. The MCP surface stays a single catch-all
// handler because it is a pipeline (authenticate, rate-limit, audit, then
// dispatch) rather than a set of independent routes: splitting it across
// patterns would either lose the shared steps or duplicate them.
//
// It is a method rather than a local in Start so tests can drive the real
// routing table. A test that calls a handler directly proves the handler works
// but not that the path reaches it, which is exactly the seam where a routing
// bug hides.
func (n *Node) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", n.serveReadiness)
	mux.HandleFunc("/health/live", n.serveLiveness)
	mux.HandleFunc("/health/ready", n.serveReadiness)
	mux.HandleFunc("/internal/control-status", n.serveControlStatus)
	mux.HandleFunc("/metrics", n.serveMetricsEndpoint)
	mux.HandleFunc("/.well-known/oauth-protected-resource", n.serveOAuthMetadata)
	mux.HandleFunc("/.well-known/oauth-protected-resource/", n.serveOAuthMetadata)
	mux.HandleFunc("/", n.serveMCP)
	return mux
}

// rejectUnauthenticated answers a request whose credentials could not be
// resolved, and records the rejection. Every path that fails to establish an
// identity goes through here, so none of them can accidentally continue.
func (n *Node) rejectUnauthenticated(w http.ResponseWriter, r *http.Request, requestID, path string) {
	n.rejectAuthentication(w, r, requestID, path, http.StatusUnauthorized, "Bearer")
}

func (n *Node) rejectAuthentication(w http.ResponseWriter, r *http.Request, requestID, path string, status int, challenge string) {
	if challenge == "" {
		challenge = "Bearer"
	}
	w.Header().Set("WWW-Authenticate", challenge)
	message := "Unauthorized"
	if status == http.StatusForbidden {
		message = "Insufficient scope"
	}
	writeJSON(w, status, map[string]string{"error": message})
	n.auditWriter.Write(&contracts.AuditEvent{
		RequestID: requestID,
		Subject:   "anonymous",
		Action:    "request.authentication",
		Allowed:   false,
		Request: &contracts.AuditRequestInfo{
			Method:  r.Method,
			Path:    path,
			Headers: audit.RedactHeaders(flattenHeaders(r.Header)),
		},
	})
}

// serveMCP is the MCP request pipeline. It answers `/_download` paths through the
// download proxy and otherwise authenticates, rate-limits, audits and dispatches
// the request to the downstream MCP server.
func (n *Node) serveMCP(w http.ResponseWriter, r *http.Request) {
	view, release := n.pinGeneration()
	defer release()
	if view == nil {
		writeJSON(w, 503, map[string]string{"error": "Gateway is shutting down"})
		return
	}
	if (isMCPPath(r.URL.Path) || isDownloadPath(r.URL.Path) != "") && view.authorizationStale(time.Now()) {
		w.Header().Set("Retry-After", "1")
		writeJSON(w, 503, map[string]string{"error": "Applied authorization policy is stale"})
		return
	}
	view.serveGenerationMCP(w, r)
}

func (n *Node) serveGenerationMCP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path

	// Download proxy endpoint (before the MCP path check — it has its own
	// pattern and must not require an MCP POST body).

	if downloadMatch := isDownloadPath(path); downloadMatch != "" {
		n.downloadProxy.ServeDownload(w, r, downloadMatch, func(serverID string) (string, map[string]string, error) {
			snap := n.reg.Get(serverID)
			if snap == nil || snap.Status != registry.StatusConnected || !snap.Config.Expose {
				return "", nil, fmt.Errorf("server %s unavailable", serverID)
			}
			origin := snap.Config.URL
			if origin == "" && len(snap.Pods) > 0 {
				for _, pod := range snap.Pods {
					if pod.Status != "error" {
						origin = pod.URL
						break
					}
				}
			}
			headers, err := auth.DownstreamHeaders(snap.Config.ToRouteServerEntry())
			if err != nil {
				// An unresolvable credential must fail the download rather than
				// fetch it without the authentication the route declares.
				return "", nil, err
			}
			return origin, headers, nil
		})
		return
	}

	// MCP endpoints.
	if !isMCPPath(path) {
		writeJSON(w, 404, map[string]string{"error": "Not found"})
		return
	}

	// Read body early (needed for GoodCrew token + task handler).
	var body []byte
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		var err error
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, 10<<20))
		if err != nil {
			writeJSON(w, 413, map[string]string{"error": "Request body too large"})
			return
		}
	}

	// Authenticate.
	requestID := r.Header.Get("X-Request-ID")
	if requestID == "" {
		requestID = uuid.New().String()
	}

	n.mu.RLock()
	authenticator := n.authenticator
	handler := n.gatewayHandler
	n.mu.RUnlock()

	if authenticator == nil || handler == nil {
		writeJSON(w, 503, map[string]string{"error": "Gateway not ready"})
		return
	}

	// Check for internal manager token or GoodCrew token.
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
				return
			}
			goodcrewToken = token
		}
		if (n.cfg.AuthMode == "keycloak" || n.cfg.AuthMode == "") && !n.cfg.DevAuth && (authHeader != "" || goodcrewToken != "" || n.cfg.OAuthResourceURL != "") {
			var status int
			var challenge string
			user, status, challenge = n.authenticateBearer(r, authenticator, goodcrewToken)
			if status != http.StatusOK {
				n.rejectAuthentication(w, r, requestID, path, status, challenge)
				return
			}
		} else {
			result, err := authenticator.Authenticate(r.Context(), authHeader, goodcrewToken)
			if err != nil {
				n.rejectUnauthenticated(w, r, requestID, path)
				return
			}
			user = result.User
		}
	}

	// Rate limiting.
	if !internalManager && n.limiter != nil && !n.limiter.Allow(user.Subject) {
		writeJSON(w, 429, map[string]string{"error": "Rate limit exceeded"})
		n.auditWriter.Write(&contracts.AuditEvent{
			RequestID: requestID,
			Subject:   user.Subject,
			Username:  user.Username,
			Action:    "rate.limit",
			Allowed:   false,
		})
		return
	}

	// Audit successful authentication.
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

	// Extract server ID from path.
	serverID := extractServerID(path)

	// Publication routing: /mcp/publish/:id
	publicationID := extractPublicationID(path)
	var publication contracts.RouteToolPublication
	if publicationID != "" {
		pubs := n.getPublications()
		pub, ok := pubs[publicationID]
		if !ok {
			writeJSON(w, 404, map[string]string{"error": "Tool publication not found"})
			return
		}
		// Check all source servers are connected.
		for _, binding := range pub.Tools {
			snap := n.reg.Get(binding.SourceServerID)
			if snap == nil || snap.Status != registry.StatusConnected {
				w.Header().Set("Retry-After", "1")
				writeJSON(w, 503, map[string]string{"error": "Tool publication is not ready"})
				return
			}
		}
		publication = pub
	}

	// Host-based routing.
	if serverID == "" && publicationID == "" {
		host := strings.ToLower(r.Host)
		if hostServer, ok := n.cfg.HostRoutes[host]; ok {
			serverID = hostServer
		}
	}

	// Direct server readiness check.
	if serverID != "" && publicationID == "" {
		snap := n.reg.Get(serverID)
		if snap == nil {
			writeJSON(w, 404, map[string]string{"error": "MCP service not found"})
			return
		}
		if snap.Status != registry.StatusConnected {
			w.Header().Set("Retry-After", "1")
			writeJSON(w, 503, map[string]string{"error": "MCP service is not ready"})
			return
		}
	}

	// Only accept POST for MCP.
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "Method not allowed"})
		return
	}

	// Reconstruct body reader for the handler.
	r.Body = io.NopCloser(bytes.NewReader(body))

	// Forward to gateway handler.
	if publicationID != "" {
		handler.ServePublication(w, r, user, requestID, publicationID, publication, internalManager)
	} else {
		handler.ServeMCP(w, r, user, requestID, serverID)
	}
}

// --- helpers ---

func isMCPPath(path string) bool {
	if path == "/mcp" {
		return true
	}
	if strings.HasPrefix(path, "/mcp/") {
		return true
	}
	return false
}

func extractServerID(path string) string {
	if path == "/mcp" {
		return ""
	}
	trimmed := strings.TrimPrefix(path, "/mcp/")
	if idx := strings.Index(trimmed, "/"); idx >= 0 {
		trimmed = trimmed[:idx]
	}
	if trimmed == "" || trimmed == "publish" {
		return ""
	}
	return trimmed
}

func extractBearer(header string) string {
	if !strings.HasPrefix(header, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(header[7:])
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func isDownloadPath(path string) string {
	// /mcp/:id/_download
	const prefix = "/mcp/"
	const suffix = "/_download"
	if !strings.HasPrefix(path, prefix) || !strings.HasSuffix(path, suffix) {
		return ""
	}
	// The two ends must leave room for the id: without this guard
	// "/mcp/_download" reaches path[5:4] and panics, and serve() calls this
	// before authentication — an unauthenticated request would take the
	// handler down.
	if len(path) <= len(prefix)+len(suffix) {
		return ""
	}
	middle := path[len(prefix) : len(path)-len(suffix)]
	if middle == "" || strings.Contains(middle, "/") {
		return ""
	}
	return middle
}

func extractPublicationID(path string) string {
	if !strings.HasPrefix(path, "/mcp/publish/") {
		return ""
	}
	id := path[len("/mcp/publish/"):]
	if id == "" || strings.Contains(id, "/") {
		return ""
	}
	return id
}

func flattenHeaders(h http.Header) map[string]string {
	m := make(map[string]string, len(h))
	for k, vs := range h {
		if len(vs) > 0 {
			m[strings.ToLower(k)] = vs[0]
		}
	}
	return m
}
