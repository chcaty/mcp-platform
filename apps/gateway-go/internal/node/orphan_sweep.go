package node

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/registry"
)

// startOrphanSweep owns the timer and goroutine together. Stopping a ticker
// alone cannot wake a goroutine waiting on its channel.
func (n *Node) startOrphanSweep(parent context.Context) {
	if n.tasks == nil {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	n.mu.Lock()
	n.orphanCancel, n.orphanDone = cancel, done
	n.mu.Unlock()
	go func() {
		defer close(done)
		interval := 30 * time.Second
		if n.cfg.TaskOrphanGrace > 0 {
			interval = max(time.Second, min(n.cfg.TaskOrphanGrace, interval))
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				n.sweepTaskOrphans(ctx)
			}
		}
	}()
}

func (n *Node) stopOrphanSweep(ctx context.Context) error {
	n.mu.RLock()
	cancel, done := n.orphanCancel, n.orphanDone
	n.mu.RUnlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("stop orphan task sweep: %w", ctx.Err())
	}
}

func (n *Node) applyTopologyEffects(ctx context.Context, previous []registry.ServerSnapshot, doc *contracts.RoutesDocument) {
	if n.tasks == nil {
		return
	}
	for id := range n.taskOrphans {
		if _, present := doc.Servers[id]; present {
			delete(n.taskOrphans, id)
		}
	}
	// Removing a whole service switches cleanup to its own grace period.
	for replica := range n.pendingPodSweeps {
		if _, present := doc.Servers[replica.ServerID]; !present {
			delete(n.pendingPodSweeps, replica)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, maintenanceBudget)
	defer cancel()
	now := time.Now()
	for _, old := range previous {
		current, present := doc.Servers[old.ID]
		if !present {
			if n.cfg.TaskOrphanGrace > 0 {
				n.taskOrphans[old.ID] = now
			}
			continue
		}
		n.failTasksOnDepartedPods(ctx, old.ID, old.Pods, current.Pods, now)
	}
}

// sweepTaskOrphans retries replica cleanup and retires tasks of absent services.
func (n *Node) sweepTaskOrphans(ctx context.Context) {
	ts := n.taskStore()
	if ts == nil {
		return
	}

	// A topology change and a destructive sweep must observe the same generation.
	// A busy publication takes priority. The next tick retries unswept records.
	if !n.snapshotGate.TryAcquire(1) {
		return
	}
	defer n.snapshotGate.Release(1)
	ctx, cancel := context.WithTimeout(ctx, maintenanceBudget)
	defer cancel()
	n.retryPodSweeps(ctx)
	now := time.Now()
	for id, missingSince := range n.taskOrphans {
		if ctx.Err() != nil {
			return
		}
		// Republished? Clear the orphan mark.
		if n.reg.Get(id) != nil {
			delete(n.taskOrphans, id)
			continue
		}
		if now.Sub(missingSince) < n.cfg.TaskOrphanGrace {
			continue
		}
		failed, err := ts.FailTasksForServer(ctx, id,
			fmt.Sprintf("MCP server %s is no longer deployed", id))
		if err != nil {
			slog.Warn("failed to close out orphan tasks", "server", id, "error", err)
			continue
		}
		delete(n.taskOrphans, id)
		if failed > 0 {
			slog.Warn("marked orphan tasks failed", "server", id, "count", failed,
				"grace_ms", n.cfg.TaskOrphanGrace.Milliseconds())
		}
	}
}
