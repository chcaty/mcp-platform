package deploy

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync/atomic"

	"github.com/mcp-platform/contracts"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
	"golang.org/x/sync/errgroup"
)

// PrepareRecovery marks deployments whose process died mid-operation as
// starting before asynchronous startup recovery runs.
func (m *Manager) PrepareRecovery(ctx context.Context) error {
	if err := statestore.EnsureLoaded(ctx, m.store); err != nil {
		return err
	}
	m.observationMu.Lock()
	defer m.observationMu.Unlock()
	_, err := m.store.Mutate(ctx, func(document *Document) error {
		now := deploymentTimestamp()
		for id, deployment := range document.Deployments {
			if !shouldRestore(deployment) {
				continue
			}
			if m.activeOperations[id] {
				continue
			}
			m.invalidateObservations(id)
			deployment.State = contracts.DeploymentStarting
			deployment.InternalURL = ""
			// Keep the last successful container identity as a recovery hint. The
			// driver still inspects it and probes health before reusing it.
			deployment.Error = ""
			deployment.UpdatedAt = now
			document.Deployments[id] = deployment
		}
		return nil
	})
	return err
}

// RestoreDesiredState retries every deployment that should be running.
//
// PrepareRecovery marks interrupted deployments as starting. This pass resumes
// each persisted runtime revision instead of resolving current source again.
//
// A single deployment that cannot be restored must not abort the others: each
// failure is recorded on its own record by retry(), so the Console shows which
// one failed while the rest come back.
func (m *Manager) RestoreDesiredState(ctx context.Context) error {
	if err := statestore.EnsureLoaded(ctx, m.store); err != nil {
		return err
	}
	document := m.store.Get()

	recoverable := make([]string, 0, len(document.Deployments))
	for id, deployment := range document.Deployments {
		// `stopped` is a deliberate state, and a record without an image or a
		// runtime was never deployed by this platform.
		if !shouldRestore(deployment) {
			continue
		}
		recoverable = append(recoverable, id)
	}
	if len(recoverable) == 0 {
		return nil
	}
	sort.Strings(recoverable)
	slog.Info("restoring the desired state of deployments", "count", len(recoverable))

	const maxConcurrent = 4
	var group errgroup.Group
	group.SetLimit(maxConcurrent)
	var failures atomic.Int64

	for _, id := range recoverable {
		if ctx.Err() != nil {
			break
		}
		group.Go(func() error {
			// Go may have waited for a slot while cancellation stopped active
			// recoveries. Do not start another instance after that transition.
			if ctx.Err() != nil {
				return nil
			}

			restored, err := m.retryExclusive(ctx, id, nil, true)
			if ctx.Err() != nil {
				return nil
			}
			switch {
			case err != nil:
				slog.Error("failed to restore a deployment", "deployment", id, "error", err)
			case restored != nil && restored.State == contracts.DeploymentError:
				slog.Error("failed to restore desired state", "deployment", id, "error", restored.Error)
			default:
				return nil
			}
			failures.Add(1)
			return nil // A failed instance must not stop independent recoveries.
		})
	}
	_ = group.Wait() // Workers account for ordinary failures independently.
	if err := ctx.Err(); err != nil {
		return err
	}

	if count := failures.Load(); count > 0 {
		return fmt.Errorf("restore: %d of %d deployment(s) could not be restored", count, len(recoverable))
	}
	return nil
}

func shouldRestore(deployment contracts.Deployment) bool {
	return deployment.State != contracts.DeploymentStopped && deployment.Image != "" && deployment.Runtime != nil
}
