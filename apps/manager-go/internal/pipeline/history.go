package pipeline

import (
	"context"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
)

// HasActive includes the queued interval before a build/deployment exists.
func (m *Manager) HasActive(ctx context.Context, repoID string, allow func(string) bool) (bool, error) {
	return database.ReadProjection(ctx, m.store, func(document PipelinesDocument) bool {
		for _, pipeline := range document.Pipelines {
			if pipeline.RepoID != repoID || allow != nil && !allow(pipeline.McpID) {
				continue
			}
			switch pipeline.Phase {
			case contracts.PipelineQueued, contracts.PipelineBuilding, contracts.PipelineDeploying, contracts.PipelineCanceling, contracts.PipelineFailing:
				return true
			}
		}
		return false
	})
}
