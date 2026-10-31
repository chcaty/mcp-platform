// MCP Platform Gateway — Go implementation.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mcp-platform/gateway/internal/config"
	"github.com/mcp-platform/gateway/internal/node"
)

// shutdownBudget bounds the cleanup after the drain. It is deliberately separate
// from the drain deadline: a drain sharing this budget would leave Close with an
// expired context once the drain delay reached the budget, and Close would then
// fail without stopping its subsystems.
const shutdownBudget = 30 * time.Second

func main() {
	// Structured logging.
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})))

	// Register before any network initialization so a blocked startup is cancelable.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		slog.Error("gateway stopped with an error", "error", err)
		os.Exit(1)
	}
	slog.Info("gateway stopped")
}

func run(ctx context.Context, args []string) (runErr error) {
	cfg, err := config.LoadWithArgs(args)
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	n, err := node.NewWithContext(ctx, cfg)
	if err != nil {
		if errors.Is(err, context.Canceled) && ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("create Gateway: %w", err)
	}
	// This also releases resources when Start cannot bind its listener or finish
	// LKG restoration. os.Exit in main runs only after cleanup has returned.
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		runErr = errors.Join(runErr, n.Close(shutdownCtx))
	}()
	if err := n.Start(ctx); err != nil {
		if errors.Is(err, context.Canceled) && ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("start Gateway: %w", err)
	}
	select {
	case <-ctx.Done():
		slog.Info("received shutdown signal")
		// Stop advertising readiness first, then keep serving for the configured
		// drain delay so kube-proxy removes this replica from Endpoints before
		// the listener closes and in-flight requests finish. The drain carries
		// its own deadline so the deferred Close below still gets its full budget.
		drainCtx, cancelDrain := context.WithTimeout(context.Background(), cfg.ShutdownDrain+time.Second)
		n.Drain(drainCtx)
		cancelDrain()
		return nil
	case err := <-n.ServeErrors():
		return fmt.Errorf("Gateway HTTP server stopped: %w", err)
	}
}
