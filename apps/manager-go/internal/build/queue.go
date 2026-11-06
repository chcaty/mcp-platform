package build

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/mcp-platform/contracts"
)

// runQueuedJob is the build handler for the shared work queue.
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
	_, err := m.mutateJob(ctx, job.ID, func(current *contracts.BuildJob) (*contracts.BuildJob, error) {
		if current == nil || current.Phase != contracts.BuildQueued {
			return nil, context.Canceled
		}
		current.Phase = contracts.BuildCloning
		current.StartedAt = nowISO()
		return current, nil
	})
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			slog.Error("build: cannot persist job start", "jobId", job.ID, "error", err)
		}
		return
	}
	m.appendLog(job.ID, fmt.Sprintf("[build] %s started\n", job.McpID))

	setPhase := func(apply func(*contracts.BuildJob)) error { return m.persistPhase(ctx, job.ID, apply) }
	if err := m.runBuild(ctx, job, setPhase); err != nil {
		if ctx.Err() != nil || errors.Is(err, errBuildNoLongerActive) {
			return
		}
		message := err.Error()
		m.appendLog(job.ID, fmt.Sprintf("[build] failed: %s\n", message))
		// Persistence retries until this failure is recorded or the job stops.
		_ = setPhase(func(current *contracts.BuildJob) {
			current.Phase = contracts.BuildFailed
			current.FinishedAt = nowISO()
			current.Error = message
			current.Checks = append(current.Checks, contracts.BuildCheck{ID: "build", Status: "failed", Detail: message})
		})
	}
}

var errBuildNoLongerActive = errors.New("build is no longer active")

// A claimed job is no longer eligible for dispatch. Keep its executor result
// while storage is unavailable; repeating a build could push its tags again.
func (m *Manager) persistPhase(ctx context.Context, id string, apply func(*contracts.BuildJob)) error {
	for attempt := 0; ; attempt++ {
		_, err := m.mutateJob(ctx, id, func(current *contracts.BuildJob) (*contracts.BuildJob, error) {
			if current == nil || current.Phase == contracts.BuildCanceling || terminalBuildPhases[current.Phase] {
				return nil, errBuildNoLongerActive
			}
			apply(current)
			return current, nil
		})
		if err == nil || errors.Is(err, errBuildNoLongerActive) || ctx.Err() != nil {
			return err
		}
		if attempt == 0 {
			slog.Warn("build: retrying job state write", "jobId", id, "error", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
