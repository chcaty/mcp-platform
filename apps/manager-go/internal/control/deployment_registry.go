package control

import (
	"context"
	"log/slog"
	"strings"

	"github.com/mcp-platform/contracts"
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
					URL:         runtime.JoinMcpURL(deployment.InternalURL, endpoint.Path),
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
	Reload(ctx context.Context, id string, config contracts.McpServerConfig) (*ServerSnapshot, error)
	// Remove forgets one route.
	Remove(ctx context.Context, id string) error
	// List returns every route snapshot, in unspecified order.
	List() []ServerSnapshot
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

// ServerOrigin is where a listed server actually comes from.
type ServerOrigin string

const (
	// OriginDeployment is a persisted container deployment.
	OriginDeployment ServerOrigin = "deployment"
	// OriginConfig is the platform config (`config.mcpServers`).
	OriginConfig ServerOrigin = "config"
	// OriginSource is a local source MCP.
	OriginSource ServerOrigin = "source"
	// OriginUnknown is an id no source holds.
	OriginUnknown ServerOrigin = "unknown"
)

// ServerProvenance is the ownership view of one server id.
//
// The service catalog is fed by several independent sources, so one id can exist
// in one of them without existing in another, and can even be held by two at
// once. A delete that only clears one source therefore leaves the entry behind
// and it reappears on the next restart.
type ServerProvenance struct {
	ID string `json:"id"`
	// Origin is the primary owner: the source whose config the registry is
	// currently serving.
	Origin ServerOrigin `json:"origin"`
	// Owners lists every source that currently holds this id, ordered
	// deployment, config, source. More than one means cleanup must touch each of
	// them or the entry resurrects.
	Owners []ServerOrigin `json:"owners"`
	// Deployment is the persisted record, when one holds the id.
	Deployment *contracts.Deployment `json:"deployment,omitempty"`
	// Running is true when the persisted record still points at an instance we
	// manage.
	Running bool `json:"running"`
}

// DeploymentFinder is the deployment-manager slice provenance resolution needs.
type DeploymentFinder interface {
	// FindByServerID returns the deployment that owns one gateway server id.
	FindByServerID(ctx context.Context, serverID string) (*contracts.Deployment, error)
}

// ResolveServerProvenance inspects every registration source for one id. A
// lookup that fails or finds nothing yields no deployment owner, and an id no
// source holds is reported as unknown.
//
// sourceIDs is a getter for the current set of source-managed ids (the
// `mcp-services/` scan or `--source-registry` file). Source ownership is
// transitive — the registry serves the same config — so without it those ids
// would be misclassified as unknown and the console could not tell the user to
// edit the source directory instead of looking for a config row.
func ResolveServerProvenance(ctx context.Context, deployments DeploymentFinder, id string,
	registeredConfig *contracts.McpServerConfig, sourceIDs func() map[string]bool) ServerProvenance {
	var deployment *contracts.Deployment
	if deployments != nil {
		found, err := deployments.FindByServerID(ctx, id)
		if err != nil {
			slog.Debug("deployment lookup failed during provenance resolution", "server", id, "error", err)
		} else {
			deployment = found
		}
	}

	owners := []ServerOrigin{}
	if deployment != nil {
		owners = append(owners, OriginDeployment)
	}
	if registeredConfig != nil {
		owners = append(owners, OriginConfig)
	}
	if sourceIDs != nil && sourceIDs()[id] {
		owners = append(owners, OriginSource)
	}

	origin := OriginUnknown
	if len(owners) > 0 {
		origin = owners[0]
	}
	// A persisted record counts as a managed instance while it is healthy or
	// still starting up.
	running := deployment != nil &&
		(deployment.State == contracts.DeploymentHealthy || deployment.State == contracts.DeploymentStarting)
	return ServerProvenance{
		ID:         id,
		Origin:     origin,
		Owners:     owners,
		Deployment: deployment,
		Running:    running,
	}
}
