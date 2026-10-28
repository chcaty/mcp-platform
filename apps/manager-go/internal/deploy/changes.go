package deploy

import (
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/changes"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

func trackDeploymentChanges(store statestore.Store[Document]) *changes.Index {
	return changes.Track(store, "Deployments", func(d Document) map[string]contracts.Deployment { return d.Deployments },
		func(_ string, deployment contracts.Deployment) changes.Scope {
			return changes.Scope{Repository: deployment.RepoID, MCP: deployment.McpID}
		})
}

func (m *Manager) WatchRepository(repoID string, allow func(string) bool) changes.Revision {
	return m.changes.Watch(repoID, allow)
}
