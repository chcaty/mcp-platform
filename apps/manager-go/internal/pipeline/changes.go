package pipeline

import (
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/changes"
	"github.com/mcp-platform/manager/internal/database"
)

func trackPipelineChanges(store database.StateStore[PipelinesDocument]) *changes.Index {
	return changes.Track(store, "Pipelines", func(d PipelinesDocument) map[string]contracts.Pipeline { return d.Pipelines },
		func(_ string, job contracts.Pipeline) changes.Scope {
			return changes.Scope{Repository: job.RepoID, MCP: job.McpID}
		})
}

func (m *Manager) WatchRepository(repoID string, allow func(string) bool) changes.Revision {
	return m.changes.Watch(repoID, allow)
}
