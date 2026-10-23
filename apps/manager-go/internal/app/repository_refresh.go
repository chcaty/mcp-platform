package app

import (
	"context"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mcp-platform/manager/internal/control"
)

// startRepositoryRefresh discovers new commits without building or deploying.
// One goroutine performs each sync, so a slow fetch cannot overlap the next one.
func startRepositoryRefresh(ctx context.Context, plane *control.ControlPlane, logger *slog.Logger) func() {
	if plane == nil || plane.Catalog() == nil {
		return func() {}
	}
	interval := 5 * time.Minute
	if raw := strings.TrimSpace(os.Getenv("MCP_REPOSITORY_SYNC_INTERVAL_MS")); raw != "" {
		milliseconds, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			logger.Warn("invalid repository sync interval; using default", "value", raw)
		} else if milliseconds <= 0 {
			return func() {}
		} else {
			interval = time.Duration(milliseconds) * time.Millisecond
		}
	}
	refreshCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTicker(interval)
		defer timer.Stop()
		for {
			if err := plane.Catalog().Sync(refreshCtx, nil); err != nil && refreshCtx.Err() == nil {
				logger.Error("repository background sync failed", "error", err)
			} else if refreshCtx.Err() == nil {
				if err := plane.Reconcile(refreshCtx); err != nil {
					logger.Error("repository catalog reconciliation failed", "error", err)
				}
			}
			select {
			case <-refreshCtx.Done():
				return
			case <-timer.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}
