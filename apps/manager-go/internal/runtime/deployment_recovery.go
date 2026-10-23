package runtime

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
)

// PrepareRecovery marks deployments whose process died mid-operation as
// starting before asynchronous startup recovery runs.
func (m *DeploymentManager) PrepareRecovery(ctx context.Context) error {
	if err := database.EnsureLoaded(ctx, m.store); err != nil {
		return err
	}
	m.observationMu.Lock()
	defer m.observationMu.Unlock()
	_, err := m.store.Mutate(ctx, func(document *DeploymentsDocument) error {
		now := deploymentTimestamp()
		for id, deployment := range document.Deployments {
			if deployment.State == contracts.DeploymentStopped || deployment.Image == "" || deployment.Runtime == nil {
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
// PrepareRecovery only *marks* a deployment whose process died mid-operation as
// starting; nothing else ever brings it back. Without this pass a restart leaves
// every such record marked "starting" forever and the instances are never
// recreated, which is why the Node Manager retries each recoverable deployment at
// startup (main.ts).
//
// A single deployment that cannot be restored must not abort the others: each
// failure is recorded on its own record by retry(), so the Console shows which
// one failed while the rest come back.
func (m *DeploymentManager) RestoreDesiredState(ctx context.Context) error {
	if err := database.EnsureLoaded(ctx, m.store); err != nil {
		return err
	}
	document := m.store.Get()

	recoverable := make([]string, 0, len(document.Deployments))
	for id, deployment := range document.Deployments {
		// `stopped` is a deliberate state, and a record without an image or a
		// runtime was never deployed by this platform.
		if deployment.State == contracts.DeploymentStopped || deployment.Image == "" || deployment.Runtime == nil {
			continue
		}
		recoverable = append(recoverable, id)
	}
	if len(recoverable) == 0 {
		return nil
	}
	sort.Strings(recoverable)
	slog.Info("restoring the desired state of deployments", "count", len(recoverable))

	// Bounded concurrency: the Node Manager uses Promise.all, but an unbounded
	// fan-out would hit the container runtime with one request per deployment at
	// once.
	const maxConcurrent = 4
	semaphore := make(chan struct{}, maxConcurrent)
	var waitGroup sync.WaitGroup
	var mu sync.Mutex
	var failures int

	for _, id := range recoverable {
		waitGroup.Add(1)
		semaphore <- struct{}{}
		go func(id string) {
			defer waitGroup.Done()
			defer func() { <-semaphore }()

			restored, err := m.Retry(ctx, id)
			switch {
			case err != nil:
				slog.Error("failed to restore a deployment", "deployment", id, "error", err)
			case restored != nil && restored.State == contracts.DeploymentError:
				slog.Error("failed to restore desired state", "deployment", id, "error", restored.Error)
			default:
				return
			}
			mu.Lock()
			failures++
			mu.Unlock()
		}(id)
	}
	waitGroup.Wait()

	if failures > 0 {
		return fmt.Errorf("restore: %d of %d deployment(s) could not be restored", failures, len(recoverable))
	}
	return nil
}
