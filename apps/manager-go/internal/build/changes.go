package build

import (
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/changes"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

func trackBuildChanges(store statestore.Store[Document]) *changes.Index {
	return changes.Track(store, "Jobs", func(d Document) map[string]contracts.BuildJob { return d.Jobs },
		func(_ string, job contracts.BuildJob) changes.Scope {
			return changes.Scope{Repository: job.RepoID, MCP: job.McpID}
		})
}

func (m *Manager) WatchRepository(repoID string, allow func(string) bool) changes.Revision {
	return m.changes.Watch(repoID, allow)
}
