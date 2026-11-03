package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/mcp-platform/manager/internal/foundation/httpx"
	"github.com/mcp-platform/mcpapps/sandbox"
)

// Signing lives behind Console admission and JSON mutation protection. The
// isolated sandbox origin has no route that can sign or loosen a policy.
func (s *Server) routeAppSandbox(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	issuer, err := sandbox.New(sandbox.Options{Keys: []string{s.config.GatewayDownloadSecret}, PublicBaseURL: s.config.GatewayPublicBaseURL})
	if err != nil || s.config.GatewayPublicBaseURL == "" {
		httpx.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "MCP App sandbox requires GATEWAY_PUBLIC_BASE_URL and the shared GATEWAY_DOWNLOAD_SECRET"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	var policy sandbox.Policy
	if json.NewDecoder(r.Body).Decode(&policy) != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid MCP App sandbox configuration"})
		return
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && origin != policy.HostOrigin {
		httpx.WriteJSON(w, http.StatusForbidden, map[string]any{"error": "Sandbox host origin must match the Console request origin"})
		return
	}
	address, err := issuer.IssueURL(policy)
	if err != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"url": address})
}
