package control

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/mcp-platform/contracts"
	gatewaypublish "github.com/mcp-platform/manager/internal/gateway/publish"
)

// deploymentRemoval distinguishes runtime teardown from cleanup failure. A
// failed teardown can leave a stopped record for retry; cleanup failure must
// never be reported as a completed deletion.
type RemovalResult struct {
	Removed    bool
	Purged     bool
	Deployment *contracts.Deployment
	Err        error
	CleanupErr error
}

// RemoveManagedServer owns the complete removal operation. Persisted
// route configuration is removed before the runtime is torn down; a failed
// write therefore leaves the deployment available for a safe retry.
func (p *Plane) RemoveManagedServer(ctx context.Context, id string, purge, purgeStorage bool) RemovalResult {
	result := RemovalResult{}
	var existing *contracts.Deployment
	if deployments := p.Deployments(); deployments != nil {
		var err error
		existing, err = deployments.FindByServerID(ctx, id)
		if err != nil {
			result.CleanupErr = fmt.Errorf("find deployment for %s: %w", id, err)
			return result
		}
	}
	if existing == nil && !purge {
		return result
	}
	serverIDs := []string{id}
	if existing != nil {
		serverIDs = append(serverIDs, gatewaypublish.DeploymentServerIDs(existing)...)
	}
	// A deployment and its endpoints may be removed by different aliases.
	// Lock all affected routes in the same order before changing their state.
	slices.Sort(serverIDs)
	serverIDs = slices.Compact(serverIDs)
	err := p.withServerWrites(ctx, serverIDs, func() error {
		result = p.removeServerRoutes(ctx, existing, serverIDs, purge, purgeStorage)
		return result.CleanupErr
	})
	result.CleanupErr = err
	return result
}

func (p *Plane) withServerWrites(ctx context.Context, sortedIDs []string, operation func() error) error {
	if len(sortedIDs) == 0 {
		return operation()
	}
	return p.serverWrites.RunContext(ctx, sortedIDs[0], func() error {
		return p.withServerWrites(ctx, sortedIDs[1:], operation)
	})
}

func (p *Plane) removeServerRoutes(ctx context.Context, existing *contracts.Deployment, serverIDs []string, purge, purgeStorage bool) RemovalResult {
	result := RemovalResult{Deployment: existing}
	if store := p.Config(); store != nil {
		if err := store.DeleteServers(ctx, serverIDs); err != nil {
			result.CleanupErr = fmt.Errorf("persist removal of server routes: %w", err)
			return result
		}
	}

	if existing != nil {
		deployments := p.Deployments()
		var deployment *contracts.Deployment
		if purge {
			deployment, result.Err = deployments.Forget(ctx, existing.ID, purgeStorage)
		} else {
			deployment, result.Err = deployments.Remove(ctx, existing.ID, purgeStorage)
		}
		result.Removed = true
		if deployment != nil {
			result.Deployment = deployment
		}
	}
	var failures []error
	if registry := p.Registry(); registry != nil {
		for _, serverID := range serverIDs {
			if err := registry.Remove(ctx, serverID); err != nil {
				failures = append(failures, fmt.Errorf("remove registry entry %s: %w", serverID, err))
			}
		}
	}
	if err := p.PublishRoutes(ctx); err != nil {
		failures = append(failures, fmt.Errorf("publish removed routes: %w", err))
	}
	if p.ServiceCatalog() != nil {
		if err := p.RefreshCatalog(ctx); err != nil {
			failures = append(failures, fmt.Errorf("refresh service catalog: %w", err))
		}
	}
	if existing != nil && purge {
		remaining, err := p.Deployments().FindByServerID(ctx, existing.ID)
		if err != nil {
			failures = append(failures, fmt.Errorf("confirm deployment removal: %w", err))
		} else {
			result.Purged = remaining == nil
		}
	}
	result.CleanupErr = errors.Join(failures...)
	return result
}
