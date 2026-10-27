package build

import (
	"context"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/work"
)

func pendingBuilds(store database.StateStore[BuildsDocument]) *work.Pending {
	return work.Track(store, "Jobs", func(d BuildsDocument) map[string]contracts.BuildJob { return d.Jobs }, func(job contracts.BuildJob) (string, bool) {
		switch job.Phase {
		case contracts.BuildCanceling:
			return "0:" + job.CreatedAt, true
		case contracts.BuildQueued:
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
