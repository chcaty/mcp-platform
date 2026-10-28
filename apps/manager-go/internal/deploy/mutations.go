package deploy

import (
	"context"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
)

func (m *Manager) mutateDeployment(ctx context.Context, id string, mutate func(*contracts.Deployment) (*contracts.Deployment, error)) (*contracts.Deployment, error) {
	return database.MutateEntity(ctx, m.store, "Deployments", id, mutate)
}
