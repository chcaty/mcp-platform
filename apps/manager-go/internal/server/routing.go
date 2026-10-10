package server

import (
	"net/http"
	"strings"

	"github.com/mcp-platform/manager/internal/platform"
)

// buildHandler wires the request log around the router.
func (s *Server) buildHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.route)
	return s.logRequests(mux)
}

// --- Routing -------------------------------------------------------------

// route dispatches one request.
//
// The order mirrors the removed apps/manager/src/server.ts: the health and API surfaces
// belong to the control API, /internal/* to this server (with the Runtime
// Control protocol ahead of the other internal endpoints, because it owns a
// subtree), and everything else is the Console, then a 404.
func (s *Server) route(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch {
	case path == "/health" || strings.HasPrefix(path, "/health/"):
		s.delegateAPI(w, r)
	case strings.HasPrefix(path, runtimeControlPrefix+"/") || path == runtimeControlPrefix:
		s.routeRuntimeControl(w, r)
	case strings.HasPrefix(path, "/internal/"):
		s.routeInternal(w, r, path)
	case path == "/api" || strings.HasPrefix(path, "/api/"):
		s.routeAPI(w, r)
	default:
		s.routeConsole(w, r)
	}
}

// delegateAPI hands a request to the control API.
func (s *Server) delegateAPI(w http.ResponseWriter, r *http.Request) {
	if s.api == nil {
		platform.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Management API is not configured"})
		return
	}
	s.api.Handler().ServeHTTP(w, r)
}

// routeAPI applies the Console admission check and delegates to the control API.
//
// The management API is reachable only through the Console reverse proxy when a
// console access token is configured; the token comparison is constant-time.
func (s *Server) routeAPI(w http.ResponseWriter, r *http.Request) {
	if token := strings.TrimSpace(s.config.ConsoleAccessToken); token != "" {
		if !platform.ValidHeaderToken(r, consoleTokenHeader, token) {
			platform.WriteJSON(w, http.StatusForbidden, map[string]any{
				"error": "Manager API is only available through the Console entrypoint",
			})
			return
		}
	}
	s.delegateAPI(w, r)
}

// routeConsole serves the Console bundle, falling back to a 404.
func (s *Server) routeConsole(w http.ResponseWriter, r *http.Request) {
	handled, err := ServeWebApp(w, r, WebAppOptions{Root: s.config.WebAppRoot})
	if err != nil {
		s.logger.Error("console asset could not be served", "path", r.URL.Path, "error", err)
		platform.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": "Console asset could not be served"})
		return
	}
	if handled {
		return
	}
	platform.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "Not found"})
}

// routeRuntimeControl mounts the Runtime Agent control protocol.
func (s *Server) routeRuntimeControl(w http.ResponseWriter, r *http.Request) {
	if s.runtimeControl == nil {
		platform.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Runtime control is not configured"})
		return
	}
	s.runtimeControl.Handler().ServeHTTP(w, r)
}

// --- Internal endpoints --------------------------------------------------

// routeInternal dispatches the /internal/* endpoints this server owns.
func (s *Server) routeInternal(w http.ResponseWriter, r *http.Request, path string) {
	switch {
	case r.Method == http.MethodGet && path == "/internal/snapshot":
		s.handleSnapshotPoll(w, r)
	case r.Method == http.MethodGet && path == "/internal/snapshot/stream":
		s.handleSnapshotStream(w, r)
	case path == "/internal/control-status":
		s.handleControlStatus(w, r)
	case path == "/internal/learned-resources":
		s.handleLearnedResources(w, r)
	case strings.HasPrefix(path, internalRegistryPrefix):
		s.handleInternalRegistryServer(w, r, path)
	default:
		platform.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "Not found"})
	}
}
