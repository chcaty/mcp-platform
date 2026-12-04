package adminapi

import (
	"net/http"

	"github.com/mcp-platform/contracts"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	"github.com/mcp-platform/manager/internal/platform"
)

// apiServerAuthentication answers GET and PUT
// /api/servers/:id/authentication.
//
// PUT mirrors the TypeScript: it persists the downstream authentication,
// republishes the routes and reloads the route with the merged config. GET is
// the read side of the same resource (the TypeScript Console reads the value
// from the server snapshot instead, so this is the only added route).
func (api *API) apiServerAuthentication(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		api.apiServerAuthenticationGet(w, r)
	case http.MethodPut:
		api.apiServerAuthenticationPut(w, r)
	default:
		apiMethodNotAllowed(w, "GET, PUT")
	}
}

// apiServerAuthenticationGet returns the effective downstream authentication.
func (api *API) apiServerAuthenticationGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	current := api.apiServerBaseConfig(r.Context(), id)
	if current == nil {
		apiError(w, http.StatusNotFound, "Unknown MCP server")
		return
	}
	config := api.apiPlatformConfig()
	var authentication *contracts.DownstreamAuthentication
	if config.DownstreamAuth != nil {
		authentication = config.DownstreamAuth[id]
	}
	if authentication == nil {
		authentication = current.Authentication
	}
	if authentication == nil {
		apiWriteJSON(w, http.StatusOK, nil)
		return
	}
	apiWriteJSON(w, http.StatusOK, authentication)
}

// apiServerAuthenticationPut stores a downstream authentication configuration.
func (api *API) apiServerAuthenticationPut(w http.ResponseWriter, r *http.Request) {
	api.secretMutationMu.Lock()
	defer api.secretMutationMu.Unlock()
	ctx := r.Context()
	id := r.PathValue("id")
	store := api.plane.Config()
	if store == nil {
		api.apiSubsystemUnavailable(w, "Platform configuration")
		return
	}
	registry := api.plane.Registry()
	if registry == nil {
		api.apiSubsystemUnavailable(w, "Gateway registry")
		return
	}
	current := api.apiServerBaseConfig(ctx, id)
	if current == nil {
		apiError(w, http.StatusNotFound, "Unknown MCP server")
		return
	}
	if current.Transport != "http" {
		apiError(w, http.StatusBadRequest, "Downstream authentication is only available for HTTP MCP servers")
		return
	}
	body, ok := api.apiReadBodyOrFail(w, r)
	if !ok {
		return
	}
	var authentication *contracts.DownstreamAuthentication
	if body != nil {
		valid, validOK := platform.ValidDownstreamAuthentication(body)
		if !validOK {
			apiError(w, http.StatusBadRequest, "Invalid downstream authentication configuration")
			return
		}
		authentication = valid
	}
	if !api.allowAuthenticationMutation(r, id, authentication) {
		apiError(w, http.StatusForbidden, secretScopeError)
		return
	}
	if err := store.SetDownstreamAuth(ctx, id, authentication); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := api.apiPublish(ctx); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	next := *current
	next.Authentication = authentication
	snapshot, err := registry.Reload(ctx, id, next)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	target := "none"
	if authentication != nil {
		target = authentication.Type
	}
	api.apiAuditWrite(ctx, r, apiAuditEntry{Action: "server.authentication.update", ServerID: id, Target: target})
	apiWriteJSON(w, http.StatusOK, mcpstate.RedactSnapshot(*snapshot))
}
