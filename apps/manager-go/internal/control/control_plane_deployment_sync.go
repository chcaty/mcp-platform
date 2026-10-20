package control

import (
	"context"

	"github.com/mcp-platform/contracts"
)

// syncDeploymentServers keeps the registry in step with a deployment's endpoints.
// A stopped deployment loses its registrations; a healthy one replaces any
// endpoints removed from the manifest and sweeps stale registrations.
func (p *ControlPlane) syncDeploymentServers(ctx context.Context, deployment *contracts.Deployment, previous *contracts.Deployment) {
	registry := p.Registry()
	if registry == nil {
		return
	}
	previousIDs := DeploymentServerIDs(previous)
	if deployment == nil || deployment.State != contracts.DeploymentHealthy || deployment.InternalURL == "" {
		for _, id := range previousIDs {
			_ = registry.Remove(ctx, id)
		}
		return
	}
	configs := DeploymentServerConfigs(deployment)
	currentIDs := make(map[string]bool, len(configs))
	for _, item := range configs {
		currentIDs[item.ID] = true
	}
	for _, id := range previousIDs {
		if !currentIDs[id] {
			_ = registry.Remove(ctx, id)
		}
	}
	for _, item := range configs {
		_, _ = registry.Reload(ctx, item.ID, item.Config)
	}
	SweepDeploymentStaleEndpoints(ctx, registry, deployment, currentIDs)
}
