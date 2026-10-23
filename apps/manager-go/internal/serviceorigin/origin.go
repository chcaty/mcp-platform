// Package serviceorigin resolves the owners of a Manager service ID.
package serviceorigin

import (
	"context"
	"log/slog"

	"github.com/mcp-platform/contracts"
)

// Origin is where a listed server actually comes from.
type Origin string

const (
	// Deployment is a persisted container deployment.
	Deployment Origin = "deployment"
	// Config is the platform config (`config.mcpServers`).
	Config Origin = "config"
	// Source is a local source MCP.
	Source Origin = "source"
	// Unknown is an id no source holds.
	Unknown Origin = "unknown"
)

// Provenance is the ownership view of one server id.
//
// The service catalog is fed by several independent sources, so one id can exist
// in one of them without existing in another, and can even be held by two at
// once. A delete that only clears one source therefore leaves the entry behind
// and it reappears on the next restart.
type Provenance struct {
	ID string `json:"id"`
	// Origin is the primary owner: the source whose config the registry is
	// currently serving.
	Origin Origin `json:"origin"`
	// Owners lists every source that currently holds this id, ordered
	// deployment, config, source. More than one means cleanup must touch each of
	// them or the entry resurrects.
	Owners []Origin `json:"owners"`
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

// Resolve inspects every registration source for one id. A
// lookup that fails or finds nothing yields no deployment owner, and an id no
// source holds is reported as unknown.
//
// sourceIDs is a getter for the current set of source-managed ids (the
// `mcp-services/` scan or `--source-registry` file). Source ownership is
// transitive — the registry serves the same config — so without it those ids
// would be misclassified as unknown and the console could not tell the user to
// edit the source directory instead of looking for a config row.
func Resolve(ctx context.Context, deployments DeploymentFinder, id string,
	registeredConfig *contracts.McpServerConfig, sourceIDs func() map[string]bool) Provenance {
	var deployment *contracts.Deployment
	if deployments != nil {
		found, err := deployments.FindByServerID(ctx, id)
		if err != nil {
			slog.Debug("deployment lookup failed during provenance resolution", "server", id, "error", err)
		} else {
			deployment = found
		}
	}

	owners := []Origin{}
	if deployment != nil {
		owners = append(owners, Deployment)
	}
	if registeredConfig != nil {
		owners = append(owners, Config)
	}
	if sourceIDs != nil && sourceIDs()[id] {
		owners = append(owners, Source)
	}

	origin := Unknown
	if len(owners) > 0 {
		origin = owners[0]
	}
	// A persisted record counts as a managed instance while it is healthy or
	// still starting up.
	running := deployment != nil &&
		(deployment.State == contracts.DeploymentHealthy || deployment.State == contracts.DeploymentStarting)
	return Provenance{
		ID:         id,
		Origin:     origin,
		Owners:     owners,
		Deployment: deployment,
		Running:    running,
	}
}
