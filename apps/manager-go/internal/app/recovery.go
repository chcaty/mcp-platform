package app

import (
	"context"
	"sync"
)

// Runtime recovery outlives individual API requests, but belongs to the
// application lifetime. A failure is delivered to Run rather than only logged.
type runtimeRecovery struct {
	cancel   context.CancelFunc
	done     chan struct{}
	failures chan error
}

func startRuntimeRecovery(ctx context.Context, restore func(context.Context) error) *runtimeRecovery {
	ctx, cancel := context.WithCancel(ctx)
	recovery := &runtimeRecovery{cancel: cancel, done: make(chan struct{}), failures: make(chan error, 1)}
	go func() {
		defer close(recovery.done)
		if err := restore(ctx); err != nil && ctx.Err() == nil {
			recovery.failures <- err
		}
	}()
	return recovery
}

// controlCleanup closes resources once, after recovery and persisted workers
// finish. A caller deadline bounds waiting rather than resource ownership.
type controlCleanup struct {
	recovery     *runtimeRecovery
	closePlane   func(context.Context) error
	releaseState func() error
	closeLocal   func()
	closeHTTP    func(context.Context) error
	once         sync.Once
	done         chan struct{}
	err          error
}

func newControlCleanup(closePlane func(context.Context) error, releaseState func() error) *controlCleanup {
	return &controlCleanup{closePlane: closePlane, releaseState: releaseState, done: make(chan struct{})}
}

func (c *controlCleanup) Close(ctx context.Context) error {
	c.once.Do(func() {
		if c.recovery != nil {
			c.recovery.cancel()
		}
		go func() {
			defer close(c.done)
			if c.recovery != nil {
				<-c.recovery.done
			}
			if c.closeHTTP != nil {
				if c.err = c.closeHTTP(context.Background()); c.err != nil {
					return
				}
			}
			if c.closeLocal != nil {
				c.closeLocal()
			}
			if c.err = c.closePlane(context.Background()); c.err != nil {
				return
			}
			c.err = c.releaseState()
		}()
	})
	select {
	case <-c.done:
		return c.err
	default:
	}
	select {
	case <-c.done:
		return c.err
	case <-ctx.Done():
		return ctx.Err()
	}
}
