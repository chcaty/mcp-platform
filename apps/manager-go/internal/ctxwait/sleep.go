// Package ctxwait waits for timers while respecting context cancellation.
package ctxwait

import (
	"context"
	"time"
)

// Sleep waits for delay or returns early when ctx is canceled.
func Sleep(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
