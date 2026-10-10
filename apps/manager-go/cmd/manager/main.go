package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/mcp-platform/manager/internal/app"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	// `manager db-check` inspects the configured database against the schema the
	// platform expects and exits non-zero on any difference. It runs before the
	// server composes anything, so it is safe to point at production.
	if len(os.Args) > 1 && os.Args[1] == "db-check" {
		if err := app.CheckDatabase(context.Background(), logger); err != nil {
			logger.Error("db-check failed", "error", err)
			os.Exit(1)
		}
		return
	}

	// `manager healthcheck` probes this process's own /health endpoint and exits
	// non-zero when it does not answer. The runtime image is distroless: there is
	// no shell and no curl, so the container health check is this subcommand
	// (compose: HEALTHCHECK, Kubernetes: an exec probe on the same command).
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		if err := app.CheckHealth(context.Background(), logger); err != nil {
			logger.Error("healthcheck failed", "error", err)
			os.Exit(1)
		}
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := app.Run(ctx, logger); err != nil {
		logger.Error("manager stopped with an error", "error", err)
		os.Exit(1)
	}
}
