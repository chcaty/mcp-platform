package app

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/gatewayregistry"
)

// newSyncRegistry builds a registry with no Gateway behind it.
func newSyncRegistry(t *testing.T) *gatewayregistry.Registry {
	t.Helper()
	return gatewayregistry.NewRegistry(gatewayregistry.RegistryOptions{GatewayBaseURL: "http://gateway.invalid:8090"})
}

// triggerChange fires the registry's change notification without any network
// traffic: a disabled route is stored and finished without a connection, which
// is exactly what notify() needs. Reload calls notify() synchronously, so every
// trigger has registered its request by the time it returns.
func triggerChange(t *testing.T, r *gatewayregistry.Registry) {
	t.Helper()
	if _, err := r.Reload(context.Background(), "sync-test", contracts.McpServerConfig{Enabled: false}); err != nil {
		t.Fatalf("Reload: %v", err)
	}
}

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// TestStartCatalogSyncRebuildsOnRegistryChange pins the behaviour the Node
// Manager had (`registry.onChange(() => refreshServiceCatalog())`): a registry
// change rebuilds the catalog, because the catalog is derived from the registry
// (reconcileCatalog reads Registry.List()).
func TestStartCatalogSyncRebuildsOnRegistryChange(t *testing.T) {
	t.Parallel()
	registry := newSyncRegistry(t)

	var (
		mu    sync.Mutex
		count int
	)
	rebuilt := make(chan struct{}, 8)

	stop := startCatalogSync(context.Background(), func(context.Context) error {
		mu.Lock()
		count++
		mu.Unlock()
		select {
		case rebuilt <- struct{}{}:
		default:
		}
		return nil
	}, registry, discardLogger())
	defer stop()

	triggerChange(t, registry)

	select {
	case <-rebuilt:
	case <-time.After(5 * time.Second):
		t.Fatal("a registry change did not rebuild the catalog")
	}
}

// TestStartCatalogSyncCoalescesBursts pins the single-flight property. The
// registry notifies from inside Reload, and one publish triggers many reloads in
// a row, so an uncoalesced wiring would run a database rebuild and a route
// publish per reload — and could re-enter the reload path from the publish.
//
// The first rebuild is held open while five more changes arrive, which makes the
// assertion deterministic rather than timing-dependent: the burst must collapse
// into one additional rebuild (two in total), not one per change.
func TestStartCatalogSyncCoalescesBursts(t *testing.T) {
	t.Parallel()
	registry := newSyncRegistry(t)

	var (
		mu          sync.Mutex
		count       int
		entered     = make(chan struct{})
		release     = make(chan struct{})
		enteredOnce sync.Once
	)

	stop := startCatalogSync(context.Background(), func(context.Context) error {
		mu.Lock()
		count++
		mu.Unlock()
		enteredOnce.Do(func() { close(entered) })
		// Blocks the first rebuild only; once release is closed this returns
		// immediately, so the coalesced second pass is not held up.
		<-release
		return nil
	}, registry, discardLogger())
	defer stop()

	triggerChange(t, registry)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the first rebuild never started")
	}

	for i := 0; i < 5; i++ {
		triggerChange(t, registry)
	}
	close(release)

	// Wait for the drain to reach its second (coalesced) pass.
	if !waitFor(func() bool {
		mu.Lock()
		defer mu.Unlock()
		return count >= 2
	}, 5*time.Second) {
		mu.Lock()
		got := count
		mu.Unlock()
		t.Fatalf("after the burst the catalog was rebuilt %d times, want 2", got)
	}

	// Give any late, uncoalesced rebuild a chance to appear before asserting.
	time.Sleep(200 * time.Millisecond)

	mu.Lock()
	got := count
	mu.Unlock()
	if got != 2 {
		t.Fatalf("a burst of 6 changes rebuilt the catalog %d times, want 2 (1 in flight + 1 coalesced)", got)
	}
}

// TestStartCatalogSyncStops pins that the stop function detaches the listener:
// an unsubscribed registry must not rebuild anything after shutdown.
func TestStartCatalogSyncStops(t *testing.T) {
	t.Parallel()
	registry := newSyncRegistry(t)

	var (
		mu    sync.Mutex
		count int
	)
	stop := startCatalogSync(context.Background(), func(context.Context) error {
		mu.Lock()
		count++
		mu.Unlock()
		return nil
	}, registry, discardLogger())
	stop()

	triggerChange(t, registry)
	time.Sleep(200 * time.Millisecond)

	mu.Lock()
	got := count
	mu.Unlock()
	if got != 0 {
		t.Fatalf("after stop the catalog was rebuilt %d times, want 0", got)
	}
}

func waitFor(condition func() bool, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return condition()
}
