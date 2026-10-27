package runtime

import (
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/changes"
	"github.com/mcp-platform/manager/internal/database"
)

func trackDeploymentChanges(store database.StateStore[DeploymentsDocument]) *changes.Index {
	return changes.Track(store, "Deployments", func(d DeploymentsDocument) map[string]contracts.Deployment { return d.Deployments },
		func(_ string, deployment contracts.Deployment) changes.Scope {
			return changes.Scope{Repository: deployment.RepoID, MCP: deployment.McpID}
		})
}

func (m *DeploymentManager) WatchRepository(repoID string, allow func(string) bool) changes.Revision {
	return m.changes.Watch(repoID, allow)
}
