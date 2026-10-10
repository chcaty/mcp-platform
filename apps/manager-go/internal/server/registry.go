package server

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/platform"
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
		platform.WriteJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "Method not allowed"})
		return
	}
	if !s.authorizeInternalService(w, r) {
		return
	}

	id := strings.TrimPrefix(path, internalRegistryPrefix)
	if !serverIDPattern.MatchString(id) {
		platform.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid MCP server id"})
		return
	}

	var body internalRegistryBody
	if r.Method == http.MethodPut {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, platform.JSONBodyLimit())).Decode(&body); err != nil {
			platform.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid request body"})
			return
		}
		if !strings.HasPrefix(body.URL, "http://") && !strings.HasPrefix(body.URL, "https://") {
			platform.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "A Streamable HTTP MCP url is required"})
			return
		}
	}

	if s.plane == nil || s.plane.Config() == nil || s.plane.Registry() == nil {
		platform.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Internal service registration is not configured"})
		return
	}

	switch r.Method {
	case http.MethodPut:
		s.upsertInternalRegistryServer(w, r, id, body)
	case http.MethodDelete:
		if err := s.plane.RemoveServer(r.Context(), id); err != nil {
			s.logger.Error("internal deregistration failed", "serverId", id, "error", err)
			platform.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		platform.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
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

	// The endpoint is an upsert: an id that is already registered is updated,
	// a new one is added, so a retried registration is idempotent.
	var err error
	if _, exists := s.plane.Registry().Get(id); exists {
		err = s.plane.UpdateServer(r.Context(), id, config)
	} else {
		err = s.plane.AddServer(r.Context(), id, config)
	}
	if err != nil {
		s.logger.Error("internal registration failed", "serverId", id, "error", err)
		platform.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	if snapshot, ok := s.plane.GetServer(id); ok {
		platform.WriteJSON(w, http.StatusOK, snapshot)
		return
	}
	platform.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}
