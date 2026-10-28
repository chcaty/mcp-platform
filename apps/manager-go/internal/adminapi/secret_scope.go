package adminapi

import (
	"net/http"
	"reflect"

	"github.com/mcp-platform/contracts"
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
	current := api.apiServerBaseConfig(id)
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
		if server := api.apiServerBaseConfig(id); server != nil {
			current = server.Authentication
		}
	}
	return reflect.DeepEqual(current, next)
}

func (api *API) allowEnvSecrets(r *http.Request, next, approved contracts.DeploymentEnvOverrides) bool {
	if api.hasAllMCPAccess(r) {
		return true
	}
	for name, value := range next {
		if value.Kind == "secret" && (approved[name].Kind != "secret" || approved[name].SecretRef != value.SecretRef) {
			return false
		}
	}
	return true
}

func (api *API) requireDeploymentSecretScope(w http.ResponseWriter, r *http.Request, repoID, mcpID, targetID string, next contracts.DeploymentEnvOverrides) bool {
	if api.hasAllMCPAccess(r) {
		return true
	}
	var approved contracts.DeploymentEnvOverrides
	if manager := api.plane.Deployments(); manager != nil {
		previous, err := manager.Get(r.Context(), targetID)
		if err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return false
		}
		if previous != nil && !api.requireMCP(w, r, previous.McpID) {
			return false
		}
		if previous != nil && previous.RepoID == repoID && previous.McpID == mcpID {
			approved = previous.EnvOverrides
		}
	}
	if !api.allowEnvSecrets(r, next, approved) {
		apiError(w, http.StatusForbidden, secretScopeError)
		return false
	}
	return true
}
