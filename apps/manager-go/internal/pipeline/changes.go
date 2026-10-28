package pipeline

import (
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/changes"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

func trackPipelineChanges(store statestore.Store[Document]) *changes.Index {
	return changes.Track(store, "Pipelines", func(d Document) map[string]contracts.Pipeline { return d.Pipelines },
		func(_ string, job contracts.Pipeline) changes.Scope {
			return changes.Scope{Repository: job.RepoID, MCP: job.McpID}
		})
}

func (m *Manager) WatchRepository(repoID string, allow func(string) bool) changes.Revision {
	return m.changes.Watch(repoID, allow)
}
