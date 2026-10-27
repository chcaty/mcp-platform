package build

import (
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/changes"
	"github.com/mcp-platform/manager/internal/database"
)

func trackBuildChanges(store database.StateStore[BuildsDocument]) *changes.Index {
	return changes.Track(store, "Jobs", func(d BuildsDocument) map[string]contracts.BuildJob { return d.Jobs },
		func(_ string, job contracts.BuildJob) changes.Scope {
			return changes.Scope{Repository: job.RepoID, MCP: job.McpID}
		})
}

func (m *Manager) WatchRepository(repoID string, allow func(string) bool) changes.Revision {
	return m.changes.Watch(repoID, allow)
}
