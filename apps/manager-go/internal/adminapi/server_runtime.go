package adminapi

import (
	"maps"
	"net/http"
	"slices"
	"strconv"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/platform"
	"github.com/mcp-platform/manager/internal/serviceorigin"
)

// apiServerOriginView is the provenance body of GET /api/servers/:id/origin.
type apiServerOriginView struct {
	ID         string                   `json:"id"`
	Origin     serviceorigin.Origin     `json:"origin"`
	Owners     []serviceorigin.Origin   `json:"owners"`
	Running    bool                     `json:"running"`
	Deployment *apiOriginDeploymentView `json:"deployment,omitempty"`
}

// apiOriginDeploymentView describes the deployment behind a server id.
type apiOriginDeploymentView struct {
	ID          string                    `json:"id"`
	State       contracts.DeploymentState `json:"state"`
	Image       string                    `json:"image"`
	RepoID      string                    `json:"repoId,omitempty"`
	McpID       string                    `json:"mcpId,omitempty"`
	Driver      string                    `json:"driver"`
	ContainerID string                    `json:"containerId,omitempty"`
	InternalURL string                    `json:"internalUrl,omitempty"`
	UpdatedAt   string                    `json:"updatedAt,omitempty"`
	Shared      bool                      `json:"shared"`
	// Volumes are the volume names the instance was deployed with. Empty (or
	// absent) means a storage purge would have nothing to delete, which is what
	// keeps the Console from offering the option.
	Volumes []string `json:"volumes,omitempty"`
}

// apiDeploymentVolumeNames lists the declared volumes of a deployment's runtime
// snapshot, in a deterministic order.
func apiDeploymentVolumeNames(deployment *contracts.Deployment) []string {
	if deployment.Runtime == nil || deployment.Runtime.Docker == nil {
		return nil
	}
	return slices.Sorted(maps.Keys(deployment.Runtime.Docker.Volumes))
}

// apiServerOrigin answers GET /api/servers/:id/origin.
//
// In local mode the local-runtime source owns the answer (the service inventory
// route runs before the control API in the TypeScript); otherwise the
// multi-source provenance view is reported.
func (api *API) apiServerOrigin(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) {
		return // wrong method: the 405 and its Allow header are written
	}
	id := r.PathValue("id")
	ctx := r.Context()

	// Local hosting answers before the infrastructure capability gate. A shared
	// override store also exists in Git hosting, so its presence alone must not
	// hide a container deployment. Discovered local sources remain identifiable
	// in either mode, including services with no saved overrides.
	_, localSource := api.localSource(id)
	if local := api.plane.LocalRuntime(); local != nil && (api.apiHostingMode() == string(platform.HostingLocal) || localSource) {
		_, running := api.apiRunningStatus(id)
		if localSource || local.Get(id) != nil {
			apiWriteJSON(w, http.StatusOK, apiServerOriginView{ID: id, Origin: serviceorigin.Source, Owners: []serviceorigin.Origin{serviceorigin.Source}, Running: running})
			return
		}
		if _, ok := api.apiPlatformConfig().MCPServers[id]; ok {
			apiWriteJSON(w, http.StatusOK, apiServerOriginView{ID: id, Origin: serviceorigin.Config, Owners: []serviceorigin.Origin{serviceorigin.Config}, Running: running})
			return
		}
		apiError(w, http.StatusNotFound, "Unknown MCP server")
		return
	}

	if api.apiGate(w, capabilityRuntimeInfrastructure) {
		return
	}

	var finder serviceorigin.DeploymentFinder
	if deployments := api.plane.Deployments(); deployments != nil {
		finder = deployments
	}
	provenance := serviceorigin.Resolve(ctx, finder, id, api.apiRegisteredServer(id), nil)
	view := apiServerOriginView{
		ID:      id,
		Origin:  provenance.Origin,
		Owners:  apiNonNilOrigins(provenance.Owners),
		Running: provenance.Running,
	}
	if deployment := provenance.Deployment; deployment != nil {
		view.Deployment = &apiOriginDeploymentView{
			ID:          deployment.ID,
			State:       deployment.State,
			Image:       deployment.Image,
			RepoID:      deployment.RepoID,
			McpID:       deployment.McpID,
			Driver:      deployment.Driver,
			ContainerID: deployment.ContainerID,
			InternalURL: deployment.InternalURL,
			UpdatedAt:   deployment.UpdatedAt,
			Shared:      deployment.SharedEndpoints(),
			// The declared volume names of the deployed runtime snapshot, so the
			// Console can offer "also delete the data" only when there is any, and
			// can name what would go.
			Volumes: apiDeploymentVolumeNames(deployment),
		}
	}
	apiWriteJSON(w, http.StatusOK, view)
}

// apiRuntimeLogDeploymentView describes the deployment a runtime log came from.
type apiRuntimeLogDeploymentView struct {
	ID          string                    `json:"id"`
	State       contracts.DeploymentState `json:"state"`
	Image       string                    `json:"image"`
	Driver      string                    `json:"driver"`
	ContainerID string                    `json:"containerId,omitempty"`
	InternalURL string                    `json:"internalUrl,omitempty"`
	UpdatedAt   string                    `json:"updatedAt,omitempty"`
	Shared      bool                      `json:"shared"`
}

// apiRuntimeLogView is the GET /api/servers/:id/runtime-log body.
type apiRuntimeLogView struct {
	Available  bool                         `json:"available"`
	Reason     string                       `json:"reason,omitempty"`
	Origin     serviceorigin.Origin         `json:"origin"`
	Deployment *apiRuntimeLogDeploymentView `json:"deployment,omitempty"`
	Lines      []string                     `json:"lines"`
	Missing    *bool                        `json:"missing,omitempty"`
}

// apiServerRuntimeLog answers GET /api/servers/:id/runtime-log with the backing
// container's own output. A source-managed local process and an unmanaged
// config entry have no container to read.
func (api *API) apiServerRuntimeLog(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) {
		return // wrong method: the 405 and its Allow header are written
	}
	ctx := r.Context()
	id := r.PathValue("id")
	var finder serviceorigin.DeploymentFinder
	if deployments := api.plane.Deployments(); deployments != nil {
		finder = deployments
	}
	provenance := serviceorigin.Resolve(ctx, finder, id, api.apiRegisteredServer(id), nil)
	deployment := provenance.Deployment
	if deployment == nil {
		reason := "not-managed"
		if provenance.Origin == serviceorigin.Source {
			reason = "local-process"
		}
		apiWriteJSON(w, http.StatusOK, apiRuntimeLogView{
			Available: false,
			Reason:    reason,
			Origin:    provenance.Origin,
			Lines:     []string{},
		})
		return
	}
	manager := api.plane.Deployments()
	if manager == nil {
		api.apiSubsystemUnavailable(w, "Deployment manager")
		return
	}
	limit := apiQueryLines(r.URL.Query(), "lines", 500, 5000)
	since := r.URL.Query().Get("since")
	logs, err := manager.ReadContainerLogs(ctx, deployment.ID, limit, since)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	lines := logs.Lines
	if lines == nil {
		lines = []string{}
	}
	missing := logs.Missing
	apiWriteJSON(w, http.StatusOK, apiRuntimeLogView{
		Available: true,
		Origin:    provenance.Origin,
		Deployment: &apiRuntimeLogDeploymentView{
			ID:          deployment.ID,
			State:       deployment.State,
			Image:       deployment.Image,
			Driver:      deployment.Driver,
			ContainerID: deployment.ContainerID,
			InternalURL: deployment.InternalURL,
			UpdatedAt:   deployment.UpdatedAt,
			Shared:      deployment.SharedEndpoints(),
		},
		Lines:   lines,
		Missing: &missing,
	})
}

// apiNonNilOrigins returns a JSON array (never null) for an origin slice.
func apiNonNilOrigins(values []serviceorigin.Origin) []serviceorigin.Origin {
	if values == nil {
		return []serviceorigin.Origin{}
	}
	return values
}

// apiCountText renders `<count><suffix>` for audit targets.
func apiCountText(count int, suffix string) string {
	return strconv.Itoa(count) + suffix
}
