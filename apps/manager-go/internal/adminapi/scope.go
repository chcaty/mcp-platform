package adminapi

import (
	"context"
	"net/http"

	"github.com/mcp-platform/manager/internal/authorization"
)

type managementGrantKey struct{}

func withManagementGrant(ctx context.Context, grant *authorization.Grant) context.Context {
	return context.WithValue(ctx, managementGrantKey{}, grant)
}

func managementGrant(r *http.Request) *authorization.Grant {
	grant, _ := r.Context().Value(managementGrantKey{}).(*authorization.Grant)
	return grant
}

// Console access is admitted by server, before reaching these handlers. Only
// calls from the model MCP adapter carry a restricted authorization scope.
func (api *API) hasAllMCPAccess(r *http.Request) bool { return managementGrant(r) == nil }

func (api *API) requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	if api.hasAllMCPAccess(r) {
		return true
	}
	apiError(w, http.StatusForbidden, "This operation is only available through the Console management entrypoint")
	return false
}

func (api *API) allowsMCP(r *http.Request, id string) bool {
	grant := managementGrant(r)
	return grant == nil || grant.AllowsMCP(id)
}

func (api *API) requireMCP(w http.ResponseWriter, r *http.Request, id string) bool {
	if api.allowsMCP(r, id) {
		return true
	}
	apiError(w, http.StatusForbidden, "MCP is outside the authorization code scope")
	return false
}

func (api *API) allowsServer(r *http.Request, id string) bool {
	if managementGrant(r) == nil {
		return true
	}
	if api.plane == nil {
		return false
	}
	if deployments := api.plane.Deployments(); deployments != nil {
		deployment, err := deployments.FindByServerID(r.Context(), id)
		if err != nil {
			return false
		}
		if deployment != nil {
			return api.allowsMCP(r, deployment.McpID)
		}
	}
	if catalog := api.plane.ServiceCatalog(); catalog != nil {
		if entry := catalog.Get(id); entry != nil {
			found := false
			for _, origin := range entry.Origins {
				if origin.McpID != "" {
					found = true
					if !api.allowsMCP(r, origin.McpID) {
						return false
					}
				}
			}
			if found {
				return true
			}
		}
	}
	return api.allowsMCP(r, id)
}
