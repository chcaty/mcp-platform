// MCP Platform Gateway — Go implementation.
package main

import (
	"context"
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

	// os.Args is passed in rather than read by the config package, so a flag can
	// never be picked up by accident (a test binary's own arguments, for instance).
	cfg, err := config.LoadWithArgs(os.Args[1:])
	if err != nil {
		slog.Error("failed to load configuration", "error", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	n, err := node.New(cfg)
	if err != nil {
		slog.Error("failed to create gateway node", "error", err)
		os.Exit(1)
	}

	if err := n.Start(ctx); err != nil {
		slog.Error("failed to start gateway", "error", err)
		os.Exit(1)
	}

	// Wait for shutdown signal.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	var serveErr error
	select {
	case sig := <-sigCh:
		slog.Info("received signal, shutting down", "signal", sig)
	case serveErr = <-n.ServeErrors():
		slog.Error("gateway HTTP server stopped", "error", serveErr)
	}

	// Stop advertising readiness first, then keep serving for the configured
	// drain delay so kube-proxy removes this replica from Endpoints before
	// the listener closes and in-flight requests finish. A server that already
	// stopped (serveErr) has nothing left to advertise, so it skips the drain.
	if serveErr == nil {
		drainCtx, drainCancel := context.WithTimeout(context.Background(), cfg.ShutdownDrain+time.Second)
		n.Drain(drainCtx)
		drainCancel()
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), shutdownBudget)
	defer shutdownCancel()

	if err := n.Close(shutdownCtx); err != nil {
		slog.Error("shutdown error", "error", err)
		os.Exit(1)
	}

	slog.Info("gateway stopped")
	if serveErr != nil {
		os.Exit(1)
	}
}
