package control

import (
	"context"
	"log/slog"
	"strings"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/gatewaystate"
	"github.com/mcp-platform/manager/internal/runtime"
)

// DeploymentServerConfig is one gateway registration a deployment expands into.
type DeploymentServerConfig struct {
	// ID is the gateway server id: the deployment id for a single-endpoint
	// deployment, the endpoint id for each endpoint of a multi-endpoint one.
	ID string
	// Config is the registration the live registry is reloaded with.
	Config contracts.McpServerConfig
}

// DeploymentServerConfigs expands a deployment into its gateway registrations:
//   - multi-endpoint deployments (mcp.yaml `runtime.endpoints`, two or more):
//     one registration per endpoint id at the container base URL plus the
//     endpoint path;
//   - every other deployment: one registration whose id is the deployment id
//     and whose URL is the deployment `internalUrl` (which already contains the
//     mcp path, e.g. `http://ip:port/mcp`).
//
// Every registration is an enabled, exposed HTTP server.
func DeploymentServerConfigs(deployment *contracts.Deployment) []DeploymentServerConfig {
	if deployment == nil {
		return nil
	}
	if deployment.SharedEndpoints() {
		configs := make([]DeploymentServerConfig, 0, len(deployment.Endpoints))
		for _, endpoint := range deployment.Endpoints {
			displayName := endpoint.DisplayName
			if displayName == "" {
				displayName = deployment.ID
			}
			configs = append(configs, DeploymentServerConfig{
				ID: endpoint.ID,
				Config: contracts.McpServerConfig{
					DisplayName: displayName,
					Transport:   "http",
					URL:         runtime.JoinMCPURL(deployment.InternalURL, endpoint.Path),
					Enabled:     true,
					Expose:      true,
				},
			})
		}
		return configs
	}
	return []DeploymentServerConfig{{
		ID: deployment.ID,
		Config: contracts.McpServerConfig{
			DisplayName: deployment.ID,
			Transport:   "http",
			URL:         deployment.InternalURL,
			Enabled:     true,
			Expose:      true,
		},
	}}
}

// RegistryLike is the live-registry slice the sweeper needs. *Registry
// implements it.
type RegistryLike interface {
	// Reload (re)connects one route and refreshes its capabilities.
	Reload(ctx context.Context, id string, config contracts.McpServerConfig) (*gatewaystate.ServerSnapshot, error)
	// Remove forgets one route.
	Remove(ctx context.Context, id string) error
	// List returns every route snapshot, in unspecified order.
	List() []gatewaystate.ServerSnapshot
}

// SweepDeploymentStaleEndpoints removes gateway registrations that point at this
// deployment's container but no longer belong to it.
//
// A redeploy whose mcp.yaml `runtime.endpoints` shrank can leave the previous
// endpoint registrations behind when the old deployment record is unavailable
// (the pipeline/restart path). The container base URL is unique per instance, so
// a URL prefix match cannot hit another MCP. Removal failures are ignored: a
// stale entry is a cleanup opportunity, never a reason to fail a deploy.
func SweepDeploymentStaleEndpoints(ctx context.Context, registry RegistryLike, deployment *contracts.Deployment, currentIDs map[string]bool) {
	if registry == nil || deployment == nil || deployment.InternalURL == "" {
		return
	}
	prefix := deployment.InternalURL + "/"
	for _, snapshot := range registry.List() {
		if snapshot.Config.URL == "" || !strings.HasPrefix(snapshot.Config.URL, prefix) {
			continue
		}
		if currentIDs[snapshot.ID] {
			continue
		}
		if err := registry.Remove(ctx, snapshot.ID); err != nil {
			slog.Debug("failed to remove stale endpoint registration", "server", snapshot.ID, "error", err)
		}
	}
}
