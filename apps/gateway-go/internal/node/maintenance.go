package node

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"
)

const maintenanceBudget = 3 * time.Second

// startMaintenance keeps task load, retention and reconnect independent of
// control revision. The two owned workers have bounded work and are joined
// before stores or downstream sessions are closed.
func (n *Node) startMaintenance(ctx context.Context) {
	reconnect := n.cfg.ReconnectInterval
	if reconnect <= 0 {
		reconnect = 15 * time.Second
	}
	n.startMaintenanceWith(ctx, 2*time.Second, 30*time.Second, reconnect)
}
func (n *Node) startMaintenanceWith(parent context.Context, loads, cleanup, reconnect time.Duration) {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	n.mu.Lock()
	n.maintenanceCancel, n.maintenanceDone = cancel, done
	n.mu.Unlock()
	var wg sync.WaitGroup
	wg.Go(func() {
		loadTimer := time.NewTimer(0)
		defer loadTimer.Stop()
		cleanupTimer := time.NewTimer(0)
		defer cleanupTimer.Stop()
		changeTimer := time.NewTimer(time.Hour)
		changeTimer.Stop()
		defer changeTimer.Stop()
		var changed <-chan time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-n.taskChanges:
				if changed == nil {
					changeTimer.Reset(100 * time.Millisecond)
					changed = changeTimer.C
				}
			case <-changed:
				changed = nil
				n.refreshLoadsBounded(ctx)
			case <-loadTimer.C:
				n.refreshLoadsBounded(ctx)
				loadTimer.Reset(jitterInterval(loads))
			case <-cleanupTimer.C:
				backlog := n.cleanupTasks(ctx)
				interval := cleanup
				if backlog {
					interval = min(interval, time.Second)
				}
				cleanupTimer.Reset(jitterInterval(interval))
			}
		}
	})
	wg.Go(func() {
		timer := time.NewTimer(jitterInterval(reconnect))
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				n.reconnectRoutes(ctx)
				timer.Reset(jitterInterval(reconnect))
			}
		}
	})
	go func() { wg.Wait(); close(done) }()
}
func jitterInterval(d time.Duration) time.Duration {
	if d <= 0 {
		return time.Second
	}
	return d*4/5 + time.Duration(rand.Int64N(max(1, int64(d*2/5))))
}
func (n *Node) stopMaintenance(ctx context.Context) error {
	n.mu.RLock()
	cancel, done := n.maintenanceCancel, n.maintenanceDone
	n.mu.RUnlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("stop gateway maintenance: %w", ctx.Err())
	}
}
func (n *Node) signalTaskChange() {
	select {
	case n.taskChanges <- struct{}{}:
	default:
	}
}
func (n *Node) refreshLoadsBounded(ctx context.Context) {
	work, cancel := context.WithTimeout(ctx, maintenanceBudget)
	defer cancel()
	n.refreshTaskLoads(work)
	n.refreshPodLoads(work)
}
func (n *Node) cleanupTasks(ctx context.Context) bool {
	if n.tasks == nil {
		return false
	}
	work, cancel := context.WithTimeout(ctx, maintenanceBudget)
	defer cancel()
	removed := 0
	backlog := false
	// The stores delete at most 500 records per call; a tick also caps the number
	// of batches so sustained expiry cannot monopolize the database or worker.
	for range 8 {
		count, err := n.tasks.Cleanup(work)
		if err != nil {
			n.mu.Lock()
			n.taskCleanupError = err.Error()
			n.mu.Unlock()
			slog.Warn("task retention cleanup failed", "error", err)
			return false
		}
		removed += count
		backlog = count >= 500
		if count < 500 || work.Err() != nil {
			break
		}
	}
	n.mu.Lock()
	wasBehind := n.taskCleanupBacklog
	n.taskCleanupBacklog = backlog
	n.taskCleanupError = ""
	n.taskCleanupUpdatedAt = time.Now()
	n.mu.Unlock()
	if backlog && !wasBehind {
		slog.Warn("task retention cleanup has a backlog; continuing bounded batches")
	}
	if removed > 0 {
		slog.Info("task store: removed expired records", "count", removed)
		n.signalTaskChange()
	}
	return backlog
}
func (n *Node) reconnectRoutes(ctx context.Context) {
	// Apply and reconnect cannot publish different topologies out of order.
	if !n.snapshotGate.TryAcquire(1) {
		return
	}
	defer n.snapshotGate.Release(1)
	n.mu.RLock()
	doc := n.document
	n.mu.RUnlock()
	if doc == nil {
		return
	}
	// Unchanged healthy generations require no publication or session churn.
	needsReconnect := n.reconcilerFor(n.reg).verifyRoutes(doc.Servers) != nil
	for _, snapshot := range n.reg.List() {
		if snapshot.Status != "connected" {
			needsReconnect = true
			break
		}
		for _, pod := range snapshot.Pods {
			if !pod.Status.Alive() {
				needsReconnect = true
				break
			}
		}
	}
	if !needsReconnect {
		return
	}
	staged := n.reg.Fork()
	if err := n.reconcilerFor(staged).reconcile(ctx, doc.Servers); err != nil {
		n.discardCandidate(staged)
		slog.Warn("route reconciliation did not apply the desired configuration; retrying", "error", err)
		return
	}
	if ctx.Err() != nil {
		n.discardCandidate(staged)
		return
	}
	n.mu.RLock()
	authenticator := n.authenticator
	policy := n.policyIdentity
	n.mu.RUnlock()
	next := n.newGeneration(staged, doc, authenticator)
	next.view.policyIdentity = policy
	if err := n.publishGeneration(next); err != nil {
		n.discardCandidate(staged)
		return
	}
	n.signalTaskChange()
}
