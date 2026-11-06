package build

import (
	"context"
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
	wasQueued := false
	job, err := m.mutateJob(ctx, id, func(job *contracts.BuildJob) (*contracts.BuildJob, error) {
		if job == nil || job.Phase == contracts.BuildCanceled || job.Phase == contracts.BuildCanceling {
			return job, nil
		}
		switch job.Phase {
		case contracts.BuildQueued:
			wasQueued = true
		case contracts.BuildCloning, contracts.BuildBuilding, contracts.BuildPushing:
		default:
			return nil, lifecycle.ErrNotCancelable
		}
		job.Phase = contracts.BuildCanceling
		return job, nil
	})
	if err != nil || job == nil || job.Phase == contracts.BuildCanceled {
		return job, err
	}
	if !m.queue.Cancel(id) || wasQueued {
		// A queued build cannot start once canceling is durable. With no
		// remaining worker the request also finishes a previously failed write.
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
	_, err = m.mutateJob(ctx, id, func(job *contracts.BuildJob) (*contracts.BuildJob, error) {
		if job != nil && job.Phase == contracts.BuildCanceling {
			m.markCanceled(id, job)
		}
		return job, nil
	})
	if err != nil {
		slog.Error("build: cannot complete cancellation", "jobId", id, "error", err)
	}
}

// Once canceling is durable and execution has stopped, finish the log before
// exposing the terminal phase to a tailing client. The state mutation serializes
// competing finalizers; a failed final write can safely be retried.
func (m *Manager) markCanceled(id string, job *contracts.BuildJob) {
	m.appendLog(id, "[build] canceled\n")
	job.Phase = contracts.BuildCanceled
	job.FinishedAt = nowISO()
}
