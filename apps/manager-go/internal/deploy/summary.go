package deploy

import (
	"context"

	"github.com/mcp-platform/contracts"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

type RepositoryDeployments struct {
	Count   int
	Active  bool
	Latest  map[string]contracts.Deployment
	Running map[string]contracts.Deployment
}

// RepositorySummary selects service state independently of history pagination.
// A running instance takes precedence over a later failed/stopped replacement.
func (m *Manager) RepositorySummary(ctx context.Context, repoID string, allow func(string) bool) (RepositoryDeployments, error) {
	return statestore.ReadProjection(ctx, m.store, func(document Document) RepositoryDeployments {
		summary := RepositoryDeployments{Latest: map[string]contracts.Deployment{}, Running: map[string]contracts.Deployment{}}
		for _, deployment := range document.Deployments {
			if deployment.RepoID != repoID || allow != nil && !allow(deployment.McpID) {
				continue
			}
			summary.Count++
			deployment = sanitizeDeploymentRevision(deployment)
			if previous, ok := summary.Latest[deployment.McpID]; !ok || newerDeployment(deployment, previous) {
				summary.Latest[deployment.McpID] = deployment
			}
			switch deployment.State {
			case contracts.DeploymentStarting:
				summary.Active = true
				fallthrough
			case contracts.DeploymentHealthy, contracts.DeploymentUnhealthy:
				if previous, ok := summary.Running[deployment.McpID]; !ok || newerDeployment(deployment, previous) {
					summary.Running[deployment.McpID] = deployment
				}
			}
		}
		return summary
	})
}
