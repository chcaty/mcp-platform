package adminapi

import (
	"log/slog"
	"net/http"
	"os"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/platform"
	"github.com/mcp-platform/manager/internal/platform/envoverrides"
	mcpsource "github.com/mcp-platform/manager/internal/source"
)

// apiServerLocalRuntimeConfig answers GET and PUT
// /api/servers/:id/local-runtime-config.
//
// The route exists only in local mode: Git hosting has no supervised local
// process, so it answers the platform's capability error.
func (api *API) apiServerLocalRuntimeConfig(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet, http.MethodPut) {
		return // wrong method: the 405 and its Allow header are written
	}
	ctx := r.Context()
	id := r.PathValue("id")
	store := api.plane.LocalRuntime()
	if store == nil || (api.apiHostingMode() == string(platform.HostingGit) && api.plane.LocalSources() == nil) {
		apiWriteJSON(w, http.StatusConflict, map[string]any{
			"error":      "Local runtime configuration is unavailable in Git hosting mode",
			"code":       "PLATFORM_CAPABILITY_UNAVAILABLE",
			"capability": "localSupervisor",
		})
		return
	}
	source, known := api.localSource(id)
	if !known {
		apiError(w, http.StatusNotFound, "Unknown local MCP service")
		return
	}
	if r.Method == http.MethodGet {
		// The service must exist as a *discovered source*, not merely as a stored
		// override: the response is built from the manifest, and answering for an
		// unknown id would invent an empty configuration for a service that does
		// not exist on this host.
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
	if !api.saveLocalRuntimeOverrides(w, r, id, overrides) {
		return
	}
	// The durable desired value is already queued for retry. This request also
	// waits for an application attempt so the editor cannot report a failed
	// restart as successful. Disconnecting the editor does not discard intent.
	host := api.plane.LocalSources()
	if _, err := host.Reconcile(ctx); err != nil {
		apiError(w, http.StatusInternalServerError, "Local configuration was saved, but application failed: "+err.Error())
		return
	}
	if err := host.ServiceError(id); err != nil {
		apiError(w, http.StatusInternalServerError, "Local configuration was saved, but application failed: "+err.Error())
		return
	}
	source, known = api.localSource(id)
	if !known {
		apiError(w, http.StatusConflict, "Local configuration was saved, but the service is no longer locally managed")
		return
	}
	apiWriteJSON(w, http.StatusOK, apiLocalRuntimeConfigView(source, overrides))
}

// Credential binding validation and persistence share a short critical section.
// Slow process startup and Gateway publication must not hold this global lock.
func (api *API) saveLocalRuntimeOverrides(w http.ResponseWriter, r *http.Request, id string, overrides contracts.DeploymentEnvOverrides) bool {
	api.secretMutationMu.Lock()
	defer api.secretMutationMu.Unlock()
	ctx := r.Context()
	store := api.plane.LocalRuntime()
	var approved contracts.DeploymentEnvOverrides
	if current := store.Get(id); current != nil {
		approved = *current
	}
	if !api.allowEnvSecrets(r, overrides, approved) {
		apiError(w, http.StatusForbidden, secretScopeError)
		return false
	}
	for name := range overrides {
		if name == "PORT" || name == "MCP_PORT" {
			apiError(w, http.StatusBadRequest, name+" is managed by the local supervisor")
			return false
		}
	}
	if err := store.Set(ctx, id, overrides); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return false
	}
	api.apiAuditWrite(ctx, r, apiAuditEntry{
		Action:   "server.localRuntimeConfig.update",
		ServerID: id,
		Target:   apiCountText(len(overrides), " override(s)"),
	})
	return true
}

// localSource returns one discovered local source.
func (api *API) localSource(id string) (mcpsource.LocalService, bool) {
	if api.plane == nil {
		return mcpsource.LocalService{}, false
	}
	host := api.plane.LocalSources()
	if host == nil {
		return mcpsource.LocalService{}, false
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
func apiLocalRuntimeConfigView(source mcpsource.LocalService, overrides contracts.DeploymentEnvOverrides) contracts.LocalRuntimeConfig {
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
