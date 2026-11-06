package adminapi

import (
	"net/http"
	"sort"

	"github.com/mcp-platform/contracts"
	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
)

// apiExternalServerView is one entry of /api/external-servers.
type apiExternalServerView struct {
	ID     string                    `json:"id"`
	Config contracts.McpServerConfig `json:"config"`
}

// apiExternalServers answers GET /api/external-servers: the HTTP servers
// registered directly in the platform configuration (not deployments).
func (api *API) apiExternalServers(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) {
		return // wrong method: the 405 and its Allow header are written
	}
	config := api.apiPlatformConfig()
	views := make([]apiExternalServerView, 0, len(config.MCPServers))
	for id, server := range config.MCPServers {
		if server.Transport != "http" {
			continue
		}
		views = append(views, apiExternalServerView{ID: id, Config: server})
	}
	sortExternalServers(views)
	apiWriteJSON(w, http.StatusOK, views)
}

// sortExternalServers orders the external server list by id, matching the
// TypeScript `localeCompare` sort on the ids.
func sortExternalServers(views []apiExternalServerView) {
	sort.Slice(views, func(left, right int) bool { return views[left].ID < views[right].ID })
}

// apiServiceCatalog answers GET /api/service-catalog.
func (api *API) apiServiceCatalog(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) {
		return // wrong method: the 405 and its Allow header are written
	}
	ctx := r.Context()
	if err := api.apiRefreshDerivedState(ctx); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	catalog := api.plane.ServiceCatalog()
	if catalog == nil {
		apiWriteJSON(w, http.StatusOK, []contracts.McpServiceCatalogEntry{})
		return
	}
	entries := catalog.List()
	scope, err := api.serverScope(ctx, managementGrant(r), nil, entries)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	filtered := make([]contracts.McpServiceCatalogEntry, 0, len(entries))
	for _, entry := range entries {
		if scope.allows(entry.ID) {
			filtered = append(filtered, entry)
		}
	}
	apiWriteJSON(w, http.StatusOK, filtered)
}

// apiPlatformCurrentUserCall answers
// POST /api/platform/tools/platform_get_current_user/call by proxying the
// platform-injected tool through the Gateway's aggregate route.
func (api *API) apiPlatformCurrentUserCall(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPost) {
		return // wrong method: the 405 and its Allow header are written
	}
	registry := api.plane.Registry()
	if registry == nil {
		api.apiSubsystemUnavailable(w, "Gateway registry")
		return
	}
	ctx := r.Context()
	result, err := registry.WithAggregateUserClient(ctx, apiSimulatedUserCredential(r).Authorization, apiRequestID(r),
		func(client *mcpclient.Client) (any, error) {
			return client.CallTool(ctx, mcpstate.PlatformCurrentUserToolName, map[string]any{})
		})
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	apiWriteJSON(w, http.StatusOK, result)
}
