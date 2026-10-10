package node

import (
	"context"
	"fmt"
	"time"
)

// startOrphanSweep owns the timer and goroutine together. Stopping a ticker
// alone cannot wake a goroutine waiting on its channel.
func (n *Node) startOrphanSweep(parent context.Context) {
	if n.tasks == nil || n.cfg.TaskOrphanGrace <= 0 {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	n.mu.Lock()
	n.orphanCancel, n.orphanDone = cancel, done
	n.mu.Unlock()
	go func() {
		defer close(done)
		ticker := time.NewTicker(max(time.Second, min(n.cfg.TaskOrphanGrace, 30*time.Second)))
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
