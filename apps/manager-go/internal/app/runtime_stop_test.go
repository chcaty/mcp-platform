package app

import (
	"context"
	"testing"
	"time"

	"github.com/mcp-platform/manager/internal/bootstrap"
)

func TestTopologyStopCancelsItsOwnLoop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stop := startTopologyRefresh(ctx, nil, &bootstrap.Config{RuntimeProvider: "kubernetes", PodRefreshInterval: time.Hour}, discardLogger())
	stopped := make(chan struct{})
	go func() { stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("stop waited for the application's root context")
	}
}

func TestCatalogStopCancelsAndWaitsForReconciliation(t *testing.T) {
	registry := newSyncRegistry(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered, exited := make(chan struct{}), make(chan struct{})
	stop := startCatalogSync(ctx, func(ctx context.Context) error { close(entered); <-ctx.Done(); close(exited); return ctx.Err() }, registry, discardLogger())
	triggerChange(t, registry)
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("reconciliation did not start")
	}
	stop()
	select {
	case <-exited:
	default:
		t.Fatal("stop returned while reconciliation could still access the stores")
	}
}
