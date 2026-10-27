package build

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/lifecycle"
)

// Cancel durably records the operator's request before stopping execution.
// Waiting jobs finish immediately. Running jobs remain canceling until their
// executor returns, so retry cannot overlap an execution that is still exiting.
// Repeated requests for canceling/canceled jobs are idempotent.
func (m *Manager) Cancel(ctx context.Context, id string) (*contracts.BuildJob, error) {
	changed := false
	job, err := m.mutateJob(ctx, id, func(job *contracts.BuildJob) (*contracts.BuildJob, error) {
		if job == nil || job.Phase == contracts.BuildCanceled || job.Phase == contracts.BuildCanceling {
			return job, nil
		}
		switch job.Phase {
		case contracts.BuildQueued:
			job.Phase = contracts.BuildCanceled
			job.FinishedAt = nowISO()
		case contracts.BuildCloning, contracts.BuildBuilding, contracts.BuildPushing:
			job.Phase = contracts.BuildCanceling
		default:
			return nil, lifecycle.ErrNotCancelable
		}
		changed = true
		return job, nil
	})
	if err != nil || job == nil {
		return job, err
	}
	if changed {
		m.appendLog(id, fmt.Sprintf("[build] %s\n", job.Phase))
	}
	if !m.queue.Cancel(id) && job.Phase == contracts.BuildCanceling {
		// A prior final write may have failed after its executor exited.
		m.finishCancellation(ctx, id)
		return m.Job(ctx, id)
	}
	return job, nil
}

// finishCancellation runs only after this worker has stopped using the executor.
// Its write needs an independent, bounded context because the job's context has
// already been canceled. Recovery also closes out persisted canceling records.
func (m *Manager) finishCancellation(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	job, err := m.Job(ctx, id)
	if err != nil {
		slog.Error("build: cannot read cancellation outcome", "jobId", id, "error", err)
		return
	}
	if job == nil || job.Phase != contracts.BuildCanceling {
		return
	}
	// Readers stop tailing once canceled is visible. Flush the final line first,
	// just as the success/failure paths do. A failed state write leaves canceling
	// retryable while accurately recording that execution itself has stopped.
	m.appendLog(id, "[build] canceled\n")
	_, err = m.mutateJob(ctx, id, func(job *contracts.BuildJob) (*contracts.BuildJob, error) {
		if job != nil && job.Phase == contracts.BuildCanceling {
			job.Phase = contracts.BuildCanceled
			job.FinishedAt = nowISO()
		}
		return job, nil
	})
	if err != nil {
		slog.Error("build: cannot complete cancellation", "jobId", id, "error", err)
	}
}
