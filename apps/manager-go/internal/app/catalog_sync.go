package app

import (
	"context"
	"log/slog"
	"sync"
	"time"

	mcpregistry "github.com/mcp-platform/manager/internal/mcp/registry"
	"k8s.io/client-go/util/workqueue"
)

// startCatalogSync keeps the derived catalog in sync with registry changes.
// A single queue key coalesces bursts, including notifications received during
// reconciliation. Failures retry without requiring another registry event.
// The callback only enqueues: storage and route publication never run on the
// registry's notification stack.
func startCatalogSync(ctx context.Context, reconcile func(context.Context) error,
	registry *mcpregistry.Registry, logger *slog.Logger) func() {
	ctx, cancel := context.WithCancel(ctx)
	queue := workqueue.NewTypedRateLimitingQueue(
		workqueue.NewTypedItemExponentialFailureRateLimiter[string](time.Second, 30*time.Second))
	const catalogKey = "catalog"
	unsubscribe := registry.Subscribe(func() { queue.Add(catalogKey) })
	// Get blocks on an idle queue, so cancellation must also wake that reader
	// and stop the queue's delayed-retry goroutine.
	stopShutdown := context.AfterFunc(ctx, queue.ShutDown)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			key, shutdown := queue.Get()
			if shutdown {
				return
			}
			if ctx.Err() == nil {
				if err := reconcile(ctx); err != nil && ctx.Err() == nil {
					logger.Error("[service-catalog] synchronization failed; retrying", "error", err)
					queue.AddRateLimited(key)
				} else {
					queue.Forget(key)
				}
			}
			queue.Done(key)
		}
	}()
	return sync.OnceFunc(func() {
		unsubscribe()
		cancel()
		queue.ShutDown()
		stopShutdown()
		<-done
	})
}
