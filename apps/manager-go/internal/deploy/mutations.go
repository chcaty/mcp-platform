package deploy

import (
	"context"

	"github.com/mcp-platform/contracts"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

func (m *Manager) mutateDeployment(ctx context.Context, id string, mutate func(*contracts.Deployment) (*contracts.Deployment, error)) (*contracts.Deployment, error) {
	return statestore.MutateEntity(ctx, m.store, "Deployments", id, mutate)
}
