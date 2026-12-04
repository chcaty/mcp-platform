package adminapi

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/control"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	"github.com/mcp-platform/manager/internal/platform"
	configstore "github.com/mcp-platform/manager/internal/storage/config"
)

// --- Servers --------------------------------------------------------------

// apiServerView is one `/api/servers` entry: the redacted snapshot plus the
// Console-only projections.
type apiServerView struct {
	mcpstate.ServerSnapshot
	Playground *contracts.ServerPlaygroundConfig `json:"playground,omitempty"`
	Catalog    *apiServerCatalogView             `json:"catalog,omitempty"`
}

// apiServerCatalogView is the service-catalog projection attached to a server.
type apiServerCatalogView struct {
	UID             string                            `json:"uid"`
	OriginTypes     []string                          `json:"originTypes"`
	DesiredState    contracts.McpServiceDesiredState  `json:"desiredState"`
	ObservedState   contracts.McpServiceObservedState `json:"observedState"`
	Conflicts       []string                          `json:"conflicts"`
	LastSeenAt      string                            `json:"lastSeenAt"`
	LastConnectedAt string                            `json:"lastConnectedAt,omitempty"`
}

// apiServers answers GET /api/servers.
func (api *API) apiServers(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) {
		return // wrong method: the 405 and its Allow header are written
	}
	ctx := r.Context()
	if err := api.apiRefreshDerivedState(ctx); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	config := api.apiPlatformConfig()
	catalogStore := api.plane.ServiceCatalog()
	snapshots := api.plane.ListServers()
	grant := managementGrant(r)
	var registered map[string]*mcpstate.ServerSnapshot
	if grant != nil {
		registered = indexServerSnapshots(snapshots)
	}
	scope, err := api.serverScope(ctx, grant, registered, nil)
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	views := make([]apiServerView, 0, len(snapshots))
	for _, snapshot := range snapshots {
		if !scope.allows(snapshot.ID) {
			continue
		}
		view := apiServerView{ServerSnapshot: snapshot}
		if playground, ok := config.Playground[snapshot.ID]; ok {
			copied := playground
			view.Playground = &copied
		}
		if catalogStore != nil {
			if entry := catalogStore.Get(snapshot.ID); entry != nil {
				view.Catalog = &apiServerCatalogView{
					UID:             entry.UID,
					OriginTypes:     apiOriginTypes(entry.Origins),
					DesiredState:    entry.DesiredState,
					ObservedState:   entry.ObservedState,
					Conflicts:       apiNonNilStrings(entry.Conflicts),
					LastSeenAt:      entry.LastSeenAt,
					LastConnectedAt: entry.LastConnectedAt,
				}
				if entry.Error != "" && slices.Contains(view.Catalog.OriginTypes, "local") {
					// Expose desired-configuration failures through the existing
					// error field, while retaining the usable live connection.
					view.Error = entry.Error
				}
			}
		}
		views = append(views, view)
	}
	apiWriteJSON(w, http.StatusOK, views)
}

// apiServer answers PUT and DELETE /api/servers/:id.
func (api *API) apiServer(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPut:
		api.apiServerPut(w, r)
	case http.MethodDelete:
		api.apiServerDelete(w, r)
	default:
		apiMethodNotAllowed(w, "PUT, DELETE")
	}
}

// apiServerPut registers or replaces one HTTP MCP server, then reloads it
// through the Gateway so the live capability view matches the new config.
func (api *API) apiServerPut(w http.ResponseWriter, r *http.Request) {
	api.secretMutationMu.Lock()
	defer api.secretMutationMu.Unlock()
	ctx := r.Context()
	id := r.PathValue("id")
	if api.plane.Config() == nil {
		api.apiSubsystemUnavailable(w, "Platform configuration")
		return
	}
	if api.plane.Registry() == nil {
		api.apiSubsystemUnavailable(w, "Gateway registry")
		return
	}
	body, ok := api.apiReadBodyOrFail(w, r)
	if !ok {
		return
	}
	config, reason := platform.ValidateServerConfig(body)
	if reason != "" {
		apiError(w, http.StatusBadRequest, reason)
		return
	}
	if !api.allowServerSecretMutation(r, id, config) {
		apiError(w, http.StatusForbidden, secretScopeError)
		return
	}
	registration, err := api.plane.PutServer(ctx, id, *config, r.Header.Get("If-None-Match") == "*")
	if err != nil {
		if errors.Is(err, configstore.ErrServerExists) {
			apiError(w, http.StatusPreconditionFailed, err.Error())
			return
		}
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := api.apiRefreshDerivedState(ctx); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	action := "server.register"
	if !registration.Created {
		action = "server.update"
	}
	target := config.Command
	if config.Transport == "http" {
		target = config.URL
	}
	api.apiAuditWrite(ctx, r, apiAuditEntry{Action: action, ServerID: id, Target: target})
	apiWriteJSON(w, http.StatusOK, registration.Snapshot)
}

// apiServerDelete removes one server: it purges the deployment behind it, drops
// the live registration and forgets the persisted configuration.
//
// `?purgeStorage=true` additionally destroys the instance's persistent storage
// (PVCs / named volumes). It stays opt-in: the default delete keeps the volumes,
// so a redeploy of the same id comes back with its data.
func (api *API) apiServerDelete(w http.ResponseWriter, r *http.Request) {
	api.secretMutationMu.Lock()
	defer api.secretMutationMu.Unlock()
	ctx := r.Context()
	id := r.PathValue("id")
	purgeStorage := apiQueryBool(r.URL.Query(), "purgeStorage", false)
	removal := api.plane.RemoveManagedServer(ctx, id, true, purgeStorage)
	if removal.CleanupErr != nil {
		api.apiAuditWrite(ctx, r, apiAuditEntry{
			Action: "server.delete", ServerID: id, Failure: removal.CleanupErr,
		})
		apiError(w, http.StatusInternalServerError, removal.CleanupErr.Error())
		return
	}
	target := "config"
	if removal.Removed {
		target = "deployment"
	}
	detail := ""
	if removal.Deployment != nil {
		detail = "purged=" + apiBoolText(removal.Purged) +
			" storagePurgeRequested=" + apiBoolText(purgeStorage) +
			" instance=" + removal.Deployment.ID +
			" image=" + removal.Deployment.Image +
			" repoId=" + removal.Deployment.RepoID +
			" mcpId=" + removal.Deployment.McpID +
			" state=" + string(removal.Deployment.State)
	}
	api.apiAuditWrite(ctx, r, apiAuditEntry{
		Action: "server.delete", ServerID: id, Target: target, Detail: detail, Failure: removal.Err,
	})
	response := map[string]any{
		"ok":                true,
		"deploymentRemoved": removal.Removed,
		"purged":            removal.Purged,
	}
	if removal.Err != nil {
		response["error"] = removal.Err.Error()
	}
	apiWriteJSON(w, http.StatusOK, response)
}

// apiServerBaseConfig resolves a server's effective configuration: the
// persisted entry first, then the live registry and ready hosted sources.
// Credentials must remain repairable when the initial connection failed before
// a registry entry could be created.
func (api *API) apiServerBaseConfig(ctx context.Context, id string) *contracts.McpServerConfig {
	if config := api.apiRegisteredServer(id); config != nil {
		return config
	}
	if snapshot, ok := api.plane.GetServerRaw(id); ok {
		copied := snapshot.Config
		return &copied
	}
	if host := api.plane.LocalSources(); host != nil {
		if config, ok := host.Configs()[id]; ok {
			return &config
		}
		if source, ok := host.Sources()[id]; ok {
			return &contracts.McpServerConfig{
				DisplayName: source.DisplayName, Transport: "http", Enabled: true, Expose: true,
			}
		}
	}
	if deployments := api.plane.Deployments(); deployments != nil {
		deployment, err := deployments.FindByServerID(ctx, id)
		if err != nil {
			api.logger.Error("resolving hosted server configuration", "server", id, "error", err)
			return nil
		}
		for _, item := range control.DeploymentServerConfigs(deployment) {
			if item.ID == id {
				return &item.Config
			}
		}
	}
	return nil
}

// apiRunningStatus reports whether a route is currently connected.
func (api *API) apiRunningStatus(id string) (*mcpstate.ServerSnapshot, bool) {
	snapshot, ok := api.plane.GetServerRaw(id)
	if !ok {
		return nil, false
	}
	return snapshot, snapshot.Status == mcpstate.ServerConnected
}

// apiOriginTypes lists the distinct origin types of one catalog entry.
func apiOriginTypes(origins []contracts.McpServiceOrigin) []string {
	types := make([]string, 0, len(origins))
	seen := make(map[string]bool, len(origins))
	for _, origin := range origins {
		if seen[origin.Type] {
			continue
		}
		seen[origin.Type] = true
		types = append(types, origin.Type)
	}
	return types
}

// apiNonNilStrings returns a JSON array (never null) for a string slice.
func apiNonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// apiBoolText renders a boolean the way the TypeScript template literal does.
func apiBoolText(value bool) string {
	if value {
		return "true"
	}
	return "false"
}
