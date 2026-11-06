package pipeline

import (
	"context"

	"github.com/mcp-platform/contracts"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

func (m *Manager) mutate(ctx context.Context, id string, change func(*Record) (*Record, error)) (*Record, error) {
	return statestore.MutateEntity(ctx, m.store, "Pipelines", id, change)
}

func (m *Manager) advance(ctx context.Context, id string, apply func(*contracts.Pipeline)) error {
	_, err := m.mutate(ctx, id, func(p *Record) (*Record, error) {
		if p == nil || pipelineTerminalPhases[p.Phase] || p.Phase == contracts.PipelineCanceling || p.Phase == contracts.PipelineFailing {
			return nil, context.Canceled
		}
		apply(&p.Pipeline)
		return p, nil
	})
	return err
}
