package adminapi

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/mcp-platform/manager/internal/authorization"
)

func (api *API) apiAuthorizationStatus(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) {
		return
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	endpoint := (&url.URL{Scheme: scheme, Host: r.Host, Path: "/mcp/management"}).String()
	apiWriteJSON(w, http.StatusOK, map[string]any{"enabled": api.managementMCPEnabled, "writeEnabled": api.managementMCPWriteEnabled, "endpoint": endpoint})
}

func (api *API) apiAuthorizationCodes(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet, http.MethodPost) || !api.requireAdmin(w, r) {
		return
	}
	if api.authorization == nil {
		apiError(w, http.StatusServiceUnavailable, "Model authorization codes are unavailable")
		return
	}
	if r.Method == http.MethodGet {
		records, err := api.authorization.List(r.Context())
		if err != nil {
			api.authorizationError(w, err)
			return
		}
		apiWriteJSON(w, http.StatusOK, records)
		return
	}
	var input struct {
		Name        string     `json:"name"`
		MCPIDs      []string   `json:"mcpIds"`
		Permissions []string   `json:"permissions"`
		ExpiresAt   *time.Time `json:"expiresAt"`
	}
	body, ok := api.apiReadBodyOrFail(w, r)
	if !ok {
		return
	}
	if err := apiDecodeInto(body, &input); err != nil {
		apiError(w, http.StatusBadRequest, "Invalid authorization code request")
		return
	}
	record, code, err := api.authorization.Create(r.Context(), authorization.CreateInput{Name: input.Name, MCPIDs: input.MCPIDs, Permissions: input.Permissions, ExpiresAt: input.ExpiresAt})
	if err != nil {
		api.authorizationError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	api.apiAuditWrite(r.Context(), r, apiAuditEntry{Action: "authorization.create", Target: record.ID})
	apiWriteJSON(w, http.StatusCreated, map[string]any{"authorization": record, "code": code})
}

func (api *API) apiAuthorizationCode(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPut, http.MethodDelete) || !api.requireAdmin(w, r) {
		return
	}
	if api.authorization == nil {
		apiError(w, http.StatusServiceUnavailable, "Model authorization codes are unavailable")
		return
	}
	id := r.PathValue("id")
	if r.Method == http.MethodDelete {
		if err := api.authorization.Delete(r.Context(), id); err != nil {
			api.authorizationError(w, err)
			return
		}
		api.apiAuditWrite(r.Context(), r, apiAuditEntry{Action: "authorization.delete", Target: id})
		apiWriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	var input struct {
		Enabled *bool `json:"enabled"`
	}
	body, ok := api.apiReadBodyOrFail(w, r)
	if !ok {
		return
	}
	if err := apiDecodeInto(body, &input); err != nil || input.Enabled == nil {
		apiError(w, http.StatusBadRequest, "enabled must be a boolean")
		return
	}
	record, err := api.authorization.SetEnabled(r.Context(), id, *input.Enabled)
	if err != nil {
		api.authorizationError(w, err)
		return
	}
	api.apiAuditWrite(r.Context(), r, apiAuditEntry{Action: "authorization.update", Target: id})
	apiWriteJSON(w, http.StatusOK, record)
}

func (api *API) authorizationError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, authorization.ErrValidation):
		apiError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, authorization.ErrNotFound):
		apiError(w, http.StatusNotFound, "Unknown authorization code")
	default:
		api.logger.Error("authorization store operation failed", "error", err)
		apiError(w, http.StatusServiceUnavailable, "Model authorization code store is unavailable")
	}
}
