package local

import (
	"context"
	"log/slog"
)

// Stop cancels reconciliation and stops every child. The caller's context bounds
// waiting; cleanup continues if that budget expires, and a later Stop can join it.
func (h *Host) Stop(ctx context.Context) {
	h.stopOnce.Do(func() {
		h.cancel()
		go func() {
			defer close(h.stopDone)
			// StopAll closes admission immediately and waits for lifecycle work
			// under the supervisor's per-service locks. Do not give it an expired
			// request context, which would leave healthy children running.
			if stopper, ok := h.supervisor.(interface{ StopAll(context.Context) error }); ok {
				if err := stopper.StopAll(context.Background()); err != nil {
					slog.Warn("[source-discovery] stopping local services failed", "error", err)
				}
			}
			_ = h.reconcileGate.Acquire(context.Background(), 1)
			h.reconcileGate.Release(1)
			h.mu.RLock()
			done := h.loopDone
			h.mu.RUnlock()
			if done != nil {
				<-done
			}
		}()
	})
	select {
	case <-h.stopDone:
		return
	default:
	}
	select {
	case <-h.stopDone:
	case <-ctx.Done():
		slog.Warn("[source-discovery] shutdown wait ended; cleanup continues", "error", ctx.Err())
	}
}
