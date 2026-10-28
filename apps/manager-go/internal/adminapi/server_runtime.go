package adminapi

import (
	"log/slog"
	"maps"
	"net/http"
	"os"
	"slices"
	"strconv"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/envoverrides"
	"github.com/mcp-platform/manager/internal/serviceorigin"
	"github.com/mcp-platform/manager/internal/sourcecatalog"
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

	// The local-runtime source answers first and is deliberately not gated: in
	// the TypeScript this route is handled by the service-inventory routes,
	// which run before the capability gate (server.ts), so a local deployment
	// gets its 200/404 instead of the runtimeInfrastructure 409. The gate only
	// covers the multi-source provenance view below.
	if local := api.plane.LocalRuntime(); local != nil {
		_, running := api.apiRunningStatus(id)
		if local.Get(id) != nil {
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

// apiServerLocalRuntimeConfig answers GET and PUT
// /api/servers/:id/local-runtime-config.
//
// The route exists only in local mode: Git hosting has no supervised local
// process, so it answers the platform's capability error.
func (api *API) apiServerLocalRuntimeConfig(w http.ResponseWriter, r *http.Request) {
	api.secretMutationMu.Lock()
	defer api.secretMutationMu.Unlock()
	if !api.methods(w, r, http.MethodGet, http.MethodPut) {
		return // wrong method: the 405 and its Allow header are written
	}
	ctx := r.Context()
	id := r.PathValue("id")
	store := api.plane.LocalRuntime()
	if store == nil {
		apiWriteJSON(w, http.StatusConflict, map[string]any{
			"error":      "Local runtime configuration is unavailable in Git hosting mode",
			"code":       "PLATFORM_CAPABILITY_UNAVAILABLE",
			"capability": "localSupervisor",
		})
		return
	}
	if r.Method == http.MethodGet {
		// The service must exist as a *discovered source*, not merely as a stored
		// override: the response is built from the manifest, and answering for an
		// unknown id would invent an empty configuration for a service that does
		// not exist on this host.
		source, known := api.localSource(id)
		if !known {
			apiError(w, http.StatusNotFound, "Unknown local MCP service")
			return
		}
		overrides := store.Get(id)
		if overrides == nil {
			empty := contracts.DeploymentEnvOverrides{}
			overrides = &empty
		}
		apiWriteJSON(w, http.StatusOK, apiLocalRuntimeConfigView(source, *overrides))
		return
	}
	body, ok := api.apiReadBodyOrFail(w, r)
	if !ok {
		return
	}
	object := apiObjectBody(body)
	var raw any
	absent := true
	if object != nil {
		// A present `envOverrides: null` is an error, not "no overrides": the
		// TypeScript normaliser only accepts an omitted field.
		value, present := object["envOverrides"]
		raw, absent = value, !present
	}
	overrides, message := envoverrides.NormalizeField(raw, absent)
	if message != "" {
		apiError(w, http.StatusBadRequest, message)
		return
	}
	var approved contracts.DeploymentEnvOverrides
	if current := store.Get(id); current != nil {
		approved = *current
	}
	if !api.allowEnvSecrets(r, overrides, approved) {
		apiError(w, http.StatusForbidden, secretScopeError)
		return
	}
	for name := range overrides {
		if name == "PORT" || name == "MCP_PORT" {
			apiError(w, http.StatusBadRequest, name+" is managed by the local supervisor")
			return
		}
	}
	if err := store.Set(ctx, id, overrides); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	api.apiAuditWrite(ctx, r, apiAuditEntry{
		Action:   "server.localRuntimeConfig.update",
		ServerID: id,
		Target:   apiCountText(len(overrides), " override(s)"),
	})
	// The update answer is the same object a GET returns, including the manifest
	// members: the Console replaces its editor state with this response.
	source, known := api.localSource(id)
	if !known {
		apiError(w, http.StatusNotFound, "Unknown local MCP service")
		return
	}
	apiWriteJSON(w, http.StatusOK, apiLocalRuntimeConfigView(source, overrides))
}

// localSource returns one discovered local source.
func (api *API) localSource(id string) (sourcecatalog.DiscoveredSource, bool) {
	if api.plane == nil {
		return sourcecatalog.DiscoveredSource{}, false
	}
	host := api.plane.LocalSources()
	if host == nil {
		return sourcecatalog.DiscoveredSource{}, false
	}
	source, ok := host.Sources()[id]
	return source, ok
}

// apiLocalRuntimeConfigView renders one local service's runtime configuration.
//
// Everything but the overrides comes from the discovered source: the manifest
// the operator edits, the environment it declares, the env file it reads and the
// names it inherits. Those members used to be empty, which left the Console's
// local-variable editor blank and its reserved-name checks ineffective — the
// store only ever held the overrides.
func apiLocalRuntimeConfigView(source sourcecatalog.DiscoveredSource, overrides contracts.DeploymentEnvOverrides) contracts.LocalRuntimeConfig {
	if overrides == nil {
		overrides = contracts.DeploymentEnvOverrides{}
	}
	declared := source.Deployment.Env
	if declared == nil {
		declared = map[string]string{}
	}
	inherit := source.Deployment.InheritEnv
	if inherit == nil {
		inherit = []string{}
	}
	// Reading the manifest is best effort: a service whose manifest cannot be read
	// right now must still answer, with the rest of its configuration intact.
	manifestYAML := ""
	if content, err := os.ReadFile(source.ManifestPath); err == nil {
		manifestYAML = string(content)
	} else {
		slog.Warn("local-runtime-config: the manifest could not be read",
			"service", source.ID, "path", source.ManifestPath, "error", err)
	}
	return contracts.LocalRuntimeConfig{
		ServiceID:    source.ID,
		ManifestPath: source.ManifestPath,
		ManifestYAML: manifestYAML,
		DeclaredEnv:  declared,
		EnvFile:      source.Deployment.EnvFile,
		InheritEnv:   inherit,
		EnvOverrides: overrides,
		// The supervisor owns the port: it binds an available one and passes it
		// down, so an override of either name is refused rather than honoured.
		ReservedNames: []string{"PORT", "MCP_PORT"},
	}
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
