package local

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	mcpsource "github.com/mcp-platform/manager/internal/source"
	"k8s.io/client-go/util/workqueue"
)

// StartReconcileLoop coalesces startup, source and configuration changes into a
// single retrying worker. Repeated calls do not create additional workers.
func (h *Host) StartReconcileLoop(ctx context.Context) *mcpsource.Watcher {
	h.mu.Lock()
	if h.loopDone != nil || h.lifetime.Err() != nil {
		h.mu.Unlock()
		return nil
	}
	done := make(chan struct{})
	h.loopDone = done
	h.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(h.lifetime, cancel)
	queue := workqueue.NewTypedRateLimitingQueue(
		workqueue.NewTypedItemExponentialFailureRateLimiter[string](time.Second, 30*time.Second))
	stopQueue := context.AfterFunc(ctx, queue.ShutDown)
	const sourceKey = "local-sources"
	unsubscribe := func() {}
	if h.overrides != nil {
		unsubscribe, _ = h.overrides.Subscribe(func() { queue.Add(sourceKey) })
	}
	// Establish the baseline before discovery. A write between an initial scan
	// and a later baseline could otherwise disappear into the baseline forever.
	watcher, err := mcpsource.Watch(ctx, mcpsource.WatchOptions{
		Root: h.directory, Interval: h.watchInterval, Selection: h.watch,
		// Discover under the host's gate, once, so an API reconcile cannot
		// overtake a scan and then be overwritten by its stale desired set.
		OnDirty: func(context.Context) error { queue.Add(sourceKey); return nil },
	})
	if err != nil {
		slog.Error("[source-discovery] source watcher failed to start; changes need a restart", "error", err)
	}
	go func() {
		defer close(done)
		defer cancel()
		defer stop()
		defer stopQueue()
		defer queue.ShutDown()
		defer unsubscribe()
		if watcher != nil {
			defer watcher.Close()
		}
		for {
			key, shutdown := queue.Get()
			if shutdown {
				return
			}
			if ctx.Err() == nil {
				if err := h.reconcileWatchedSources(ctx); err != nil && ctx.Err() == nil {
					slog.Error("[source-discovery] reconciliation failed; retrying", "error", err)
					queue.AddRateLimited(key)
				} else {
					queue.Forget(key)
				}
			}
			queue.Done(key)
		}
	}()
	queue.Add(sourceKey)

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
