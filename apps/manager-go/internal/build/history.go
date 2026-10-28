package build

import (
	"context"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/history"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

func newerJob(left, right contracts.BuildJob) bool {
	if left.CreatedAt != right.CreatedAt {
		return left.CreatedAt > right.CreatedAt
	}
	return left.ID > right.ID
}

// ListPage returns a repository-scoped, newest-first authorized history page.
func (m *Manager) ListPage(ctx context.Context, repoID, mcpID string, limit, offset int, allow func(string) bool) ([]contracts.BuildJob, error) {
	if err := history.Validate(limit, offset); err != nil {
		return nil, err
	}
	var pageErr error
	page, err := statestore.ReadProjection(ctx, m.store, func(document Document) []contracts.BuildJob {
		selected, err := history.PageContext(ctx, document.Jobs, limit, offset, func(job contracts.BuildJob) bool {
			return (repoID == "" || job.RepoID == repoID) && (mcpID == "" || job.McpID == mcpID) && (allow == nil || allow(job.McpID))
		}, newerJob)
		pageErr = err
		return selected
	})
	if err != nil {
		return nil, err
	}
	return page, pageErr
}
