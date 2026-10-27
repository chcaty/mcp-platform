package pipeline

import (
	"context"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/lifecycle"
)

// Cancel is accepted only before the persisted deploying transition. Once a
// deployment starts it may already have changed the runtime; rollback/removal
// remain explicit operations. A running parent waits for its owned build to exit.
func (m *Manager) Cancel(ctx context.Context, id string) (*contracts.Pipeline, error) {
	p, err := m.mutate(ctx, id, func(p *contracts.Pipeline) (*contracts.Pipeline, error) {
		if p == nil || p.Phase == contracts.PipelineCanceled {
			return p, nil
		}
		switch p.Phase {
		case contracts.PipelineQueued:
			p.Phase = contracts.PipelineCanceled
			p.FinishedAt = pipelineNowISO()
		case contracts.PipelineBuilding, contracts.PipelineCanceling:
			p.Phase = contracts.PipelineCanceling
			p.Error = ""
		default:
			return nil, lifecycle.ErrNotCancelable
		}
		return p, nil
	})
	if err != nil || p == nil {
		return p, err
	}
	m.queue.Cancel(id)
	if p.Phase == contracts.PipelineCanceling {
		// Also resumes cleanup after a previous persistence/child-store failure.
		// Enqueue ignores an id whose original worker is still exiting.
		m.queue.Enqueue(id)
	}
	return p, nil
}
