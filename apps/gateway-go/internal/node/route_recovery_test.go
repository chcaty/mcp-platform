package node

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/registry"
)

type delayedRouteRegistry struct {
	topologyFixture
	timeout bool
}

func (r *delayedRouteRegistry) Reload(ctx context.Context, id string, config registry.RouteConfig) error {
	if r.timeout {
		<-ctx.Done()
		return ctx.Err()
	}
	r.servers[id] = registry.ServerSnapshot{ID: id, Config: config, Status: registry.StatusConnected}
	return nil
}

func TestRouteReconcileRejectsPartialTimeoutAndRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		previous := registry.RouteConfig{URL: "http://local/mcp", Enabled: true, CapabilityRevision: "old-child"}
		reg := &delayedRouteRegistry{topologyFixture: topologyFixture{servers: map[string]registry.ServerSnapshot{
			"local": {ID: "local", Config: previous, Status: registry.StatusConnected},
		}}, timeout: true}
		reconciler := routeReconciler{registry: reg, routeTimeout: time.Second}
		desired := map[string]contracts.RouteServerEntry{"local": {URL: previous.URL, CapabilityRevision: "new-child"}}
		if err := reconciler.reconcile(t.Context(), desired); err == nil {
			t.Fatal("partial route timeout was accepted as a successful application")
		}
		if t.Context().Err() != nil || reg.Get("local").Config.CapabilityRevision != "old-child" || reg.Get("local").Status != registry.StatusConnected {
			t.Fatal("local timeout canceled the parent or damaged the existing connected route")
		}
		reg.timeout = false
		if err := reconciler.reconcile(t.Context(), desired); err != nil {
			t.Fatal(err)
		}
		if reg.Get("local").Config.CapabilityRevision != "new-child" {
			t.Fatal("retry did not apply the desired capability revision")
		}
	})
}

func TestRouteReconcileRejectsMissingRouteAfterTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := &delayedRouteRegistry{topologyFixture: topologyFixture{servers: map[string]registry.ServerSnapshot{}}, timeout: true}
		if err := (routeReconciler{registry: reg, routeTimeout: time.Second}).reconcile(t.Context(), map[string]contracts.RouteServerEntry{
			"new": {URL: "http://local/mcp"},
		}); err == nil {
			t.Fatal("missing desired route was accepted")
		}
	})
}

func TestSnapshotAppliesOrdinaryUnavailableRoute(t *testing.T) {
	n := newTestNode(t, nil)
	old := newFakeDownstream(t)
	if err := n.applySnapshot(generationDoc(old.srv.URL, allAccess())); err != nil {
		t.Fatal(err)
	}
	unavailable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer unavailable.Close()
	if err := n.applySnapshot(generationDoc(unavailable.URL, allAccess())); err != nil {
		t.Fatal(err)
	}
	current := n.reg.Get("s")
	if current.Config.URL != unavailable.URL || current.Status != registry.StatusError || n.document.Servers["s"].URL != unavailable.URL {
		t.Fatal("ordinary connection failure did not publish its desired error state")
	}
}

func TestMaintenanceRepairsConnectedStaleOrMissingRoute(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "stale connected", true: "missing"}[missing], func(t *testing.T) {
			n := newTestNode(t, nil)
			downstream := newFakeDownstream(t)
			document := generationDoc(downstream.srv.URL, allAccess())
			if err := n.applySnapshot(document); err != nil {
				t.Fatal(err)
			}
			entry := document.Servers["s"]
			entry.CapabilityRevision = "new-child"
			document.Servers["s"] = entry
			// Reproduce a document acknowledged by an older Gateway while its
			// per-route timeout left an old connected entry (or no entry).
			n.mu.Lock()
			n.document = document
			n.mu.Unlock()
			if missing {
				n.reg.Remove("s")
			}
			n.reconnectRoutes(t.Context())
			current := n.reg.Get("s")
			if current == nil || current.Status != registry.StatusConnected || current.Config.CapabilityRevision != "new-child" {
				t.Fatalf("maintenance did not repair desired route: %+v", current)
			}
		})
	}
}

func TestCanceledRouteReconcileReturnsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := (routeReconciler{}).reconcile(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("reconcile error=%v, want context.Canceled", err)
	}
}
