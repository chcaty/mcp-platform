package control

import (
	"context"

	"github.com/mcp-platform/contracts"
)

// apiPlatformConfig returns the current platform configuration, or an empty one
// when the Manager runs without a configuration store (no DATABASE_URL).
func (api *ControlAPI) apiPlatformConfig() *contracts.PlatformConfig {
	if api.plane != nil {
		if store := api.plane.Config(); store != nil {
			if config := store.Get(); config != nil {
				return config
			}
		}
	}
	return &contracts.PlatformConfig{
		MCPServers:     map[string]contracts.McpServerConfig{},
		DownstreamAuth: map[string]*contracts.DownstreamAuthentication{},
		Playground:     map[string]contracts.ServerPlaygroundConfig{},
		AccessGrants:   []contracts.AccessGrant{},
	}
}

// apiRegisteredServer returns the persisted configuration of one server id.
func (api *ControlAPI) apiRegisteredServer(id string) *contracts.McpServerConfig {
	if api.plane == nil {
		return nil
	}
	config := api.apiPlatformConfig()
	server, ok := config.MCPServers[id]
	if !ok {
		return nil
	}
	return &server
}

// apiPublish republishes the gateway routes and refreshes the derived catalog
// projection, mirroring the TypeScript `publish()` helper. The derived-state
// refresh never fails the operation: a projection write failure must not turn a
// successful deploy into a failed API call.
func (api *ControlAPI) apiPublish(ctx context.Context) error {
	if api.plane == nil {
		return nil
	}
	if err := api.plane.PublishRoutes(ctx); err != nil {
		return err
	}
	return api.apiRefreshDerivedState(ctx)
}

// apiRefreshDerivedState rebuilds the unified service catalog from the current
// registry and deployment state, mirroring `refreshDerivedState`.
func (api *ControlAPI) apiRefreshDerivedState(ctx context.Context) error {
	if api.plane == nil || api.plane.ServiceCatalog() == nil {
		return nil
	}
	if err := api.plane.reconcileCatalog(ctx); err != nil {
		api.logger.Error("service catalog refresh failed", "error", err)
	}
	return nil
}
