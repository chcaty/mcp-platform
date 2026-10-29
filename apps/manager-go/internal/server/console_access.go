package server

import (
	"mime"
	"net/http"
	"strings"

	"github.com/mcp-platform/manager/internal/foundation/httpx"
)

// Browser forms must not turn the operator's private network into ambient
// authority. Console mutations use JSON and same-origin relative requests.
func allowConsoleMutation(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return true
	}
	if strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") {
		httpx.WriteJSON(w, http.StatusForbidden, map[string]any{"error": "Cross-site management requests are not allowed"})
		return false
	}
	contentType := r.Header.Get("Content-Type")
	if contentType != "" || r.ContentLength > 0 || r.ContentLength < 0 {
		mediaType, _, err := mime.ParseMediaType(contentType)
		if err != nil || mediaType != "application/json" {
			httpx.WriteJSON(w, http.StatusUnsupportedMediaType, map[string]any{"error": "Management request bodies must use application/json"})
			return false
		}
	}
	return true
}

// Console admission uses the existing optional trusted proxy credential.
// Network isolation belongs to the deployment, not an application IP allowlist.
func (s *Server) allowConsoleRequest(r *http.Request) bool {
	token := strings.TrimSpace(s.config.ConsoleAccessToken)
	return token == "" || httpx.ValidHeaderToken(r, consoleTokenHeader, token)
}
