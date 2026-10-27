package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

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

func (m *Manager) finishCancellation(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	p, err := m.Get(ctx, id)
	if err != nil || p == nil || p.Phase != contracts.PipelineCanceling {
		return
	}
	err = m.stopBuild(ctx, p.BuildID)
	// The cleanup context may have expired while the child was exiting. Keep
	// cancellation intent and a retryable error instead of reporting completion.
	writeCtx, writeCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer writeCancel()
	_, writeErr := m.mutate(writeCtx, id, func(current *contracts.Pipeline) (*contracts.Pipeline, error) {
		if current == nil || current.Phase != contracts.PipelineCanceling {
			return current, nil
		}
		if err != nil {
			current.Error = "取消构建失败，请重试取消：" + err.Error()
		} else {
			current.Phase = contracts.PipelineCanceled
			current.FinishedAt = pipelineNowISO()
			current.Error = ""
		}
		return current, nil
	})
	if writeErr != nil {
		slog.Error("pipeline: cannot persist cancellation outcome", "pipelineId", id, "error", writeErr)
	}
}

func (m *Manager) stopBuild(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	if m.builds == nil {
		return fmt.Errorf("no build manager configured")
	}
	job, err := m.builds.Cancel(ctx, id)
	if err != nil && !errors.Is(err, lifecycle.ErrNotCancelable) {
		return err
	}
	if errors.Is(err, lifecycle.ErrNotCancelable) {
		job, err = m.builds.Job(ctx, id)
		if err != nil {
			return err
		}
	}
	ticker := time.NewTicker(m.pollInterval)
	defer ticker.Stop()
	for {
		if job == nil {
			return nil
		}
		switch job.Phase {
		case contracts.BuildDone, contracts.BuildFailed, contracts.BuildCanceled:
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
		job, err = m.builds.Job(ctx, id)
		if err != nil {
			return err
		}
	}
}
