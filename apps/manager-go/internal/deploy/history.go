package deploy

import (
	"context"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/history"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

func newerDeployment(left, right contracts.Deployment) bool {
	if deploymentSortKey(left) != deploymentSortKey(right) {
		return deploymentSortKey(left) > deploymentSortKey(right)
	}
	// The legacy list sorted IDs ascending before its stable timestamp sort.
	return left.ID < right.ID
}

// ListPage returns a repository-scoped, most-recently-updated authorized page.
func (m *Manager) ListPage(ctx context.Context, repoID, mcpID string, limit, offset int, allow func(string) bool) ([]contracts.Deployment, error) {
	if err := history.Validate(limit, offset); err != nil {
		return nil, err
	}
	var pageErr error
	page, err := statestore.ReadProjection(ctx, m.store, func(document Document) []contracts.Deployment {
		selected, err := history.PageContext(ctx, document.Deployments, limit, offset, func(deployment contracts.Deployment) bool {
			return (repoID == "" || deployment.RepoID == repoID) && (mcpID == "" || deployment.McpID == mcpID) && (allow == nil || allow(deployment.McpID))
		}, newerDeployment)
		pageErr = err
		for index := range selected {
			selected[index] = sanitizeDeploymentRevision(selected[index])
		}
		return selected
	})
	if err != nil {
		return nil, err
	}
	return page, pageErr
}

// CurrentForService returns at most one complete deployment for configuration
// prefill. An active (non-stopped) instance takes precedence over a more recently
// stopped record, matching the Console's original unpaged selection semantics.
func (m *Manager) CurrentForService(ctx context.Context, repoID, mcpID string, allow func(string) bool) ([]contracts.Deployment, error) {
	return statestore.ReadProjection(ctx, m.store, func(document Document) []contracts.Deployment {
		var latest, active contracts.Deployment
		found, foundActive := false, false
		for _, deployment := range document.Deployments {
			if ctx.Err() != nil {
				return nil
			}
			if deployment.RepoID != repoID || deployment.McpID != mcpID || (allow != nil && !allow(deployment.McpID)) {
				continue
			}
			if !found || newerDeployment(deployment, latest) {
				latest, found = deployment, true
			}
			if deployment.State != contracts.DeploymentStopped && (!foundActive || newerDeployment(deployment, active)) {
				active, foundActive = deployment, true
			}
		}
		if foundActive {
			return []contracts.Deployment{sanitizeDeploymentRevision(active)}
		}
		if found {
			return []contracts.Deployment{sanitizeDeploymentRevision(latest)}
		}
		return []contracts.Deployment{}
	})
}
