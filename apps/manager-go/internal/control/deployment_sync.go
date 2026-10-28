package control

import (
	"context"
	"log/slog"
	"time"

	"github.com/mcp-platform/contracts"
	gatewaypublish "github.com/mcp-platform/manager/internal/gateway/publish"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
)

// SyncDeploymentServers keeps the registry in step with a deployment's endpoints.
// A stopped deployment loses its registrations; a healthy one replaces any
// endpoints removed from the manifest and sweeps stale registrations.
func (p *Plane) SyncDeploymentServers(ctx context.Context, deployment *contracts.Deployment, previous *contracts.Deployment) {
	registry := p.Registry()
	if registry == nil {
		return
	}
	previousIDs := gatewaypublish.DeploymentServerIDs(previous)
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
	results := make([]contracts.DeploymentVerificationEndpoint, 0, len(configs))
	for _, item := range configs {
		result := contracts.DeploymentVerificationEndpoint{ServerID: item.ID, Status: "failed"}
		snapshot, err := registry.Reload(ctx, item.ID, item.Config)
		if err != nil {
			result.Error = err.Error()
		} else if snapshot == nil {
			result.Error = "Gateway returned no server snapshot"
		} else {
			result.Tools = len(snapshot.Tools)
			result.Resources = len(snapshot.Resources)
			result.Prompts = len(snapshot.Prompts)
			if snapshot.Status == mcpstate.ServerConnected {
				result.Status = "passed"
			} else {
				result.Error = snapshot.Error
				if result.Error == "" {
					result.Error = "Gateway connection failed"
				}
			}
		}
		if len(result.Error) > 500 {
			result.Error = result.Error[:500]
		}
		results = append(results, result)
	}
	SweepDeploymentStaleEndpoints(ctx, registry, deployment, currentIDs)
	if manager := p.Deployments(); manager != nil {
		verification := contracts.DeploymentVerification{Status: "passed", CheckedAt: time.Now().UTC().Format(time.RFC3339), Endpoints: results}
		for _, result := range results {
			if result.Status != "passed" {
				verification.Status = "failed"
				break
			}
		}
		updated, err := manager.RecordVerification(ctx, *deployment, verification)
		if err != nil {
			slog.Warn("deployment Gateway verification could not be stored", "deployment", deployment.ID, "error", err)
		} else if updated != nil {
			*deployment = *updated
		}
	}
}
