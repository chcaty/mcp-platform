package ownership

import (
	"context"
	"fmt"
	"time"
)

type ownershipSession interface {
	Check(context.Context) error
	Close(context.Context) error
}

// The monitor has its own lifetime: ordinary shutdown must retain ownership
// while workers finish. Close stops and joins the check before closing pgx.Conn,
// which cannot be used concurrently.
func (g *Guard) startMonitor(interval, timeout time.Duration) {
	ctx, cancel := context.WithCancel(context.Background())
	g.stopCheck, g.monitorDone = cancel, make(chan struct{})
	go func() {
		defer close(g.monitorDone)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				checkCtx, cancelCheck := context.WithTimeout(ctx, timeout)
				err := g.session.Check(checkCtx)
				cancelCheck()
				if err != nil {
					if ctx.Err() == nil {
						g.cancel(fmt.Errorf("%w: %w", ErrLost, err))
					}
					return
				}
			}
		}
	}()
}
