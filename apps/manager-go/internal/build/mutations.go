package build

import (
	"context"

	"github.com/mcp-platform/contracts"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

func (m *Manager) mutateJob(ctx context.Context, id string, mutate func(*contracts.BuildJob) (*contracts.BuildJob, error)) (*contracts.BuildJob, error) {
	return statestore.MutateEntity(ctx, m.store, "Jobs", id, mutate)
}
