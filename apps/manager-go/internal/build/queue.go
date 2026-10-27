package build

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/mcp-platform/contracts"
)

// The drain loop this file used to own now lives in platform.JobQueue, which
// Manager uses too (internal/pipeline/queue.go): take a slot, pop ids
// until the queue is empty, and release the slot under the same lock as the
// empty-queue check. What remains here is the build-specific half — which ids
// are worth running — passed to the queue as its handler.

// runQueuedJob builds one queued job. It is the handler platform.JobQueue calls
// for every id it pops.
func (m *Manager) runQueuedJob(ctx context.Context, jobID string) {
	defer m.finishCancellation(ctx, jobID)
	job, err := m.Job(context.WithoutCancel(ctx), jobID)
	if err != nil {
		slog.Error("build: cannot load queued job", "jobId", jobID, "error", err)
		return
	}
	if job != nil && job.Phase == contracts.BuildQueued {
		m.execute(ctx, *job)
	}
}

// execute runs one build and persists every phase transition.
func (m *Manager) execute(ctx context.Context, job contracts.BuildJob) {
	setPhase := func(apply func(*contracts.BuildJob)) error {
		_, err := m.mutateJob(ctx, job.ID, func(current *contracts.BuildJob) (*contracts.BuildJob, error) {
			if current == nil || current.Phase == contracts.BuildCanceling || terminalBuildPhases[current.Phase] {
				return nil, context.Canceled
			}
			apply(current)
			return current, nil
		})
		return err
	}

	if err := setPhase(func(current *contracts.BuildJob) {
		current.Phase = contracts.BuildCloning
		current.StartedAt = nowISO()
	}); err != nil {
		if !errors.Is(err, context.Canceled) {
			slog.Error("build: cannot persist job start", "jobId", job.ID, "error", err)
		}
		return
	}
	m.appendLog(job.ID, fmt.Sprintf("[build] %s started\n", job.McpID))

	if err := m.runBuild(ctx, job, setPhase); err != nil {
		if ctx.Err() != nil {
			return
		}
		message := err.Error()
		m.appendLog(job.ID, fmt.Sprintf("[build] failed: %s\n", message))
		if err := setPhase(func(current *contracts.BuildJob) {
			current.Phase = contracts.BuildFailed
			current.FinishedAt = nowISO()
			current.Error = message
			current.Checks = append(current.Checks, contracts.BuildCheck{ID: "build", Status: "failed", Detail: message})
		}); err != nil {
			if !errors.Is(err, context.Canceled) {
				slog.Error("build: cannot persist job failure", "jobId", job.ID, "error", err)
			}
		}
	}
}
