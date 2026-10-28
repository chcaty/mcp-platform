package localsources

import (
	"context"
	"log/slog"
	"time"

	mcpsource "github.com/mcp-platform/manager/internal/source"
)

// StartReconcileLoop reconciles on startup and source changes, retrying failures.
//
// It returns immediately: the Node Manager deliberately does not block its HTTP
// listener on a source-tree scan, because on a large tree the Console would see
// connection refusals for a long time.
func (h *Host) StartReconcileLoop(ctx context.Context) *mcpsource.Watcher {
	go func() {
		for {
			if _, err := h.Reconcile(ctx); err == nil {
				return
			} else {
				slog.Error("[source-discovery] reconciliation failed; retrying", "error", err)
			}
			timer := time.NewTimer(10 * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}()

	watcher, err := mcpsource.Watch(ctx, mcpsource.WatchOptions{
		Root: h.directory,
		OnChangeErr: func([]mcpsource.LocalService) error {
			_, err := h.Reconcile(ctx)
			return err
		},
	})
	if err != nil {
		slog.Error("[source-discovery] source watcher failed to start; changes need a restart", "error", err)
		return nil
	}
	return watcher
}
