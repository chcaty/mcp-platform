package adminapi

import (
	"net/http"
	"reflect"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/lifecycle"
	"github.com/mcp-platform/manager/internal/platform/envoverrides"
)

const secretScopeError = "Administrator permission required to change platform secret bindings or their destination"

// Existing references are administrator-approved bindings to one service and
// destination. Project operators may reuse those bindings, but may not select
// arbitrary environment variables/files from a Manager or Gateway process.
// Legacy reference syntax and administrator workflows remain supported.
func (api *API) allowServerSecretMutation(r *http.Request, id string, next *contracts.McpServerConfig) bool {
	if api.hasAllMCPAccess(r) {
		return true
	}
	current := api.apiServerBaseConfig(r.Context(), id)
	if next.Authentication != nil && (current == nil || !reflect.DeepEqual(next.Authentication, current.Authentication)) {
		return false
	}
	effective := api.apiPlatformConfig().DownstreamAuth[id]
	if current != nil && effective == nil {
		effective = current.Authentication
	}
	if effective != nil && (current == nil || next.URL != current.URL || next.Transport != current.Transport) {
		return false
	}
	return true
}

func (api *API) allowAuthenticationMutation(r *http.Request, id string, next *contracts.DownstreamAuthentication) bool {
	if api.hasAllMCPAccess(r) {
		return true
	}
	current := api.apiPlatformConfig().DownstreamAuth[id]
	if current == nil {
		if server := api.apiServerBaseConfig(r.Context(), id); server != nil {
			current = server.Authentication
		}
	}
	return reflect.DeepEqual(current, next)
}

func (api *API) allowEnvSecrets(r *http.Request, next, approved contracts.DeploymentEnvOverrides) bool {
	return api.hasAllMCPAccess(r) || envoverrides.ReusesSecrets(next, approved)
}

func (api *API) modelTarget(r *http.Request, existing *contracts.Deployment) *lifecycle.DeploymentOwner {
	if api.hasAllMCPAccess(r) {
		return nil
	}
	owner := lifecycle.OwnerOf(existing)
	return &owner
}

func (api *API) deploymentTarget(w http.ResponseWriter, r *http.Request, repoID, mcpID, targetID string, next contracts.DeploymentEnvOverrides) (*contracts.Deployment, bool) {
	var existing *contracts.Deployment
	if manager := api.plane.Deployments(); manager != nil {
		var err error
		existing, err = manager.Get(r.Context(), targetID)
		if err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return nil, false
		}
		if existing != nil && !api.requireMCP(w, r, existing.McpID) {
			return nil, false
		}
	}
	var approved contracts.DeploymentEnvOverrides
	if existing != nil && existing.RepoID == repoID && existing.McpID == mcpID {
		approved = existing.EnvOverrides
	}
	if !api.allowEnvSecrets(r, next, approved) {
		apiError(w, http.StatusForbidden, secretScopeError)
		return nil, false
	}
	return existing, true
}
