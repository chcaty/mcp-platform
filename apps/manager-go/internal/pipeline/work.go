package pipeline

import (
	"context"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/work"
)

func pendingPipelines(store database.StateStore[PipelinesDocument]) *work.Pending {
	return work.Track(store, "Pipelines", func(d PipelinesDocument) map[string]contracts.Pipeline { return d.Pipelines }, func(job contracts.Pipeline) (string, bool) {
		switch job.Phase {
		case contracts.PipelineCanceling, contracts.PipelineFailing:
			return "0:" + job.CreatedAt, true
		case contracts.PipelineQueued:
			return "1:" + job.CreatedAt, true
		default:
			return "", false
		}
	})
}

func (m *Manager) PauseWork()                          { m.queue.Pause() }
func (m *Manager) StartWork(ctx context.Context) error { return m.dispatcher.Start(ctx) }
func (m *Manager) StopWork()                           { m.dispatcher.Stop() }
func (m *Manager) WaitWork(ctx context.Context) error  { return m.dispatcher.Wait(ctx) }
