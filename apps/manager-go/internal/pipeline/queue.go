package pipeline

import (
	"context"
	"errors"
	"log/slog"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/platform"
)

// The drain loop this file used to own now lives in platform.JobQueue, which
// build.Manager uses too (internal/build/queue.go): take a slot, pop ids until
// the queue is empty, and release the slot under the same lock as the
// empty-queue check. What remains here is the pipeline-specific half — which ids
// are worth running — passed to the queue as its handler.

// runQueuedPipeline runs one queued pipeline. It is the handler
// platform.JobQueue calls for every id it pops.
func (m *Manager) runQueuedPipeline(ctx context.Context, id string) {
	defer m.finishCancellation(ctx, id)
	pipeline, err := m.Get(context.WithoutCancel(ctx), id)
	if err != nil {
		slog.Error("pipeline: cannot load queued pipeline", "pipelineId", id, "error", err)
		return
	}
	if pipeline != nil && pipeline.Phase == contracts.PipelineQueued {
		m.execute(ctx, *pipeline)
	}
	if pipeline != nil && pipeline.Phase == contracts.PipelineFailing {
		m.finishFailure(ctx, id)
	}
}

// execute runs one pipeline and records its terminal phase.
func (m *Manager) execute(ctx context.Context, initial contracts.Pipeline) {
	if err := m.run(ctx, initial); err != nil {
		if errors.Is(context.Cause(ctx), platform.ErrJobQueueStopped) {
			return
		}
		m.fail(ctx, initial.ID, err)
	}
}
