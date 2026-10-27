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

func (m *Manager) finishCancellation(ctx context.Context, id string) {
	m.finishChild(ctx, id, contracts.PipelineCanceling, contracts.PipelineCanceled)
}

func (m *Manager) finishFailure(ctx context.Context, id string) {
	m.finishChild(ctx, id, contracts.PipelineFailing, contracts.PipelineFailed)
}

// Child cleanup has its own bounded context: stopping a parent must still stop
// its child, and a failed write must leave durable intent for the dispatcher.
func (m *Manager) finishChild(ctx context.Context, id string, pending, terminal contracts.PipelinePhase) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	p, err := m.Get(ctx, id)
	if err != nil {
		slog.Error("pipeline: cannot read child cleanup", "pipelineId", id, "error", err)
		return
	}
	if p == nil || p.Phase != pending {
		return
	}
	err = m.stopBuild(ctx, *p)
	var artifact *contracts.BuildJob
	if err == nil && p.BuildID != "" && p.Tag == "" && m.builds != nil {
		var job *contracts.BuildJob
		job, err = m.builds.Job(ctx, p.BuildID)
		if err == nil && completedArtifact(*p, job) {
			artifact = job
		}
	}
	if err != nil && pending == contracts.PipelineFailing {
		slog.Warn("pipeline: child failure cleanup will retry", "pipelineId", id, "error", err)
		return
	}
	writeCtx, writeCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer writeCancel()
	changed := false
	_, writeErr := m.mutate(writeCtx, id, func(current *contracts.Pipeline) (*contracts.Pipeline, error) {
		if current == nil || current.Phase != pending {
			return current, nil
		}
		if err != nil {
			current.Error = "取消构建失败，请重试取消：" + err.Error()
		} else {
			current.Phase = terminal
			current.FinishedAt = pipelineNowISO()
			if terminal == contracts.PipelineCanceled {
				current.Error = ""
			}
			if artifact != nil && completedArtifact(*current, artifact) {
				current.Tag = artifact.Tag
			}
			changed = true
		}
		return current, nil
	})
	if writeErr != nil {
		slog.Error("pipeline: cannot persist child cleanup", "pipelineId", id, "error", writeErr)
		return
	}
	if changed && terminal == contracts.PipelineFailed {
		m.settle(context.WithoutCancel(ctx), id, nil)
	}
}
func (m *Manager) stopBuild(ctx context.Context, p contracts.Pipeline) error {
	id := p.BuildID
	if id == "" {
		return nil
	}
	if m.builds == nil {
		return fmt.Errorf("no build manager configured")
	}
	job, err := m.builds.Job(ctx, id)
	if err != nil {
		return err
	}
	if job == nil {
		return nil
	}
	if !ownsChild(p, job) {
		return errChildMismatch
	}
	if job.Phase == contracts.BuildDone || job.Phase == contracts.BuildFailed || job.Phase == contracts.BuildCanceled {
		return nil
	}
	job, err = m.builds.Cancel(ctx, id)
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
		if !ownsChild(p, job) {
			return errChildMismatch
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
