package resourcestore

import (
	"context"
	"log/slog"
	"math/rand/v2"
	"time"
)

// startPruneMaintenance takes retention off the response path. Ownership writes
// remain synchronous, preserving cross-Gateway read-after-write behavior.
func (s *Postgres) startPruneMaintenance() {
	ctx, cancel := context.WithCancel(context.Background())
	s.pruneCancel = cancel
	s.pruneDone = make(chan struct{})
	go func() {
		defer close(s.pruneDone)
		interval := s.pruneInterval
		for {
			delay := interval + time.Duration(rand.Int64N(max(1, int64(interval/5))))
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			work, stop := context.WithTimeout(ctx, 3*time.Second)
			if err := s.ensureReady(work); err != nil {
				slog.Warn("learned-resource maintenance unavailable", "error", err)
			} else {
				s.pruneIfDue(work, s.clock())
			}
			stop()
			s.pruneMu.Lock()
			backlog := s.pruneBacklog
			s.pruneMu.Unlock()
			interval = s.pruneInterval
			if backlog {
				interval = min(interval, time.Second)
			}
		}
	}()
}
