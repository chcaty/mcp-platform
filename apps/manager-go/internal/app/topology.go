package app

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// topologyObserver is optional: the runtime interface remains usable by Docker,
// tests, and independently constructed drivers without background workers.
type topologyObserver interface {
	StartPodCache(context.Context) (<-chan struct{}, func(), error)
}

func startTopologyLoop(ctx context.Context, interval time.Duration, refresh func(context.Context) (bool, error), observer topologyObserver, logger *slog.Logger) func() {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		var changes <-chan struct{}
		var stopCache func()
		defer func() {
			if stopCache != nil {
				stopCache()
			}
		}()
		startCache := func() {
			if observer == nil || stopCache != nil || ctx.Err() != nil {
				return
			}
			var err error
			changes, stopCache, err = observer.StartPodCache(ctx)
			if err != nil {
				logger.Warn("[topology] replica observer could not start; retrying on the next refresh", "error", err)
			}
		}
		startCache()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				startCache()
			case _, open := <-changes:
				if !open {
					changes = nil
				}
			}
			if ctx.Err() != nil {
				return
			}
			changed, err := refresh(ctx)
			if err != nil {
				if ctx.Err() == nil {
					logger.Error("[topology] replica refresh failed", "error", err)
				}
				continue
			}
			if changed {
				logger.Info("[topology] replica set changed; republished the route snapshot")
			}
		}
	}()
	return sync.OnceFunc(func() { cancel(); <-done })
}
