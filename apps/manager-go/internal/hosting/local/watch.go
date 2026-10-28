package local

import (
	"context"
	"errors"
	"fmt"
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
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(h.lifetime, cancel)
	context.AfterFunc(ctx, func() { stop(); cancel() })
	// Establish the baseline before discovery. A write between an initial scan
	// and a later baseline could otherwise disappear into the baseline forever.
	watcher, err := mcpsource.Watch(ctx, mcpsource.WatchOptions{
		Root: h.directory,
		// Discover under the host's gate, once, so an API reconcile cannot
		// overtake a scan and then be overwritten by its stale desired set.
		OnDirty: h.reconcileWatchedSources,
	})
	if err != nil {
		slog.Error("[source-discovery] source watcher failed to start; changes need a restart", "error", err)
	}
	go func() {
		for {
			if err := h.reconcileWatchedSources(ctx); err == nil || ctx.Err() != nil {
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

	return watcher
}

// Startup and change notifications retry failed services as well as publication.
// Reconcile itself retains its API contract: individual startup errors are
// visible through ServiceError while successfully started siblings are returned.
func (h *Host) reconcileWatchedSources(ctx context.Context) error {
	if _, err := h.Reconcile(ctx); err != nil {
		return err
	}
	failures := []error{h.discoveryError()}
	for id := range h.Sources() {
		if err := h.ServiceError(id); err != nil {
			failures = append(failures, fmt.Errorf("local service %s: %w", id, err))
		}
	}
	return errors.Join(failures...)
}
