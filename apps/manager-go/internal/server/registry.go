package server

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/httpx"
)

// serverIDPattern is the id shape an internal registration may name. Mirrors
// `/^[a-zA-Z0-9][a-zA-Z0-9_-]*$/` in the removed apps/manager/src/server.ts.
var serverIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

// handleInternalRegistryServer serves the internal service-registration
// endpoint: a trusted platform component upserts or removes a route without a
// user credential.
//
// The order of checks mirrors the removed apps/manager/src/server.ts: the registration
// credential first, then the request's own validity (id, method, body), and only
// then the availability of the configuration store — a malformed request is
// rejected as such even on a Manager whose registration plane is unconfigured.
func (s *Server) handleInternalRegistryServer(w http.ResponseWriter, r *http.Request, path string) {
	if r.Method != http.MethodPut && r.Method != http.MethodDelete {
		w.Header().Set("Allow", "PUT, DELETE")
		httpx.WriteJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "Method not allowed"})
		return
	}
	if !s.authorizeInternalService(w, r) {
		return
	}

	id := strings.TrimPrefix(path, internalRegistryPrefix)
	if !serverIDPattern.MatchString(id) {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid MCP server id"})
		return
	}

	var body internalRegistryBody
	if r.Method == http.MethodPut {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.JSONBodyLimit())).Decode(&body); err != nil {
			httpx.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid request body"})
			return
		}
		if !strings.HasPrefix(body.URL, "http://") && !strings.HasPrefix(body.URL, "https://") {
			httpx.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "A Streamable HTTP MCP url is required"})
			return
		}
	}

	if s.plane == nil || s.plane.Config() == nil || s.plane.Registry() == nil {
		httpx.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Internal service registration is not configured"})
		return
	}

	switch r.Method {
	case http.MethodPut:
		s.upsertInternalRegistryServer(w, r, id, body)
	case http.MethodDelete:
		if err := s.plane.RemoveServer(r.Context(), id); err != nil {
			s.logger.Error("internal deregistration failed", "serverId", id, "error", err)
			httpx.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// internalRegistryBody is the PUT payload of the internal registry endpoint.
type internalRegistryBody struct {
	URL         string            `json:"url"`
	DisplayName string            `json:"displayName"`
	Headers     map[string]string `json:"headers"`
	Enabled     *bool             `json:"enabled"`
	Expose      *bool             `json:"expose"`
}

// upsertInternalRegistryServer registers or updates one HTTP route.
func (s *Server) upsertInternalRegistryServer(w http.ResponseWriter, r *http.Request, id string, body internalRegistryBody) {
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	expose := true
	if body.Expose != nil {
		expose = *body.Expose
	}
	displayName := body.DisplayName
	if displayName == "" {
		displayName = id
	}
	config := contracts.McpServerConfig{
		DisplayName: displayName,
		Transport:   "http",
		URL:         body.URL,
		Headers:     body.Headers,
		Enabled:     enabled,
		Expose:      expose,
	}

	registration, err := s.plane.PutServer(r.Context(), id, config, false)
	if err != nil {
		s.logger.Error("internal registration failed", "serverId", id, "error", err)
		httpx.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	httpx.WriteJSON(w, http.StatusOK, registration.Snapshot)
}
