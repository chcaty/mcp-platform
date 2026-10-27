package pipeline

import (
	"context"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
)

func (m *Manager) mutate(ctx context.Context, id string, change func(*contracts.Pipeline) (*contracts.Pipeline, error)) (*contracts.Pipeline, error) {
	return database.MutateEntity(ctx, m.store, "Pipelines", id, change)
}

func (m *Manager) advance(ctx context.Context, id string, apply func(*contracts.Pipeline)) error {
	_, err := m.mutate(ctx, id, func(p *contracts.Pipeline) (*contracts.Pipeline, error) {
		if p == nil || pipelineTerminalPhases[p.Phase] || p.Phase == contracts.PipelineCanceling || p.Phase == contracts.PipelineFailing {
			return nil, context.Canceled
		}
		apply(p)
		return p, nil
	})
	return err
}
