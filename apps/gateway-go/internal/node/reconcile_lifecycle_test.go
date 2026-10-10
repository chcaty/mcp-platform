package node

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/identity"
	"github.com/mcp-platform/gateway/internal/registry"
)

func TestReconnectRunsWithUnchangedDocument(t *testing.T) {
	n := newTestNode(t, nil)
	fake := newFakeDownstream(t)
	var healthy atomic.Bool
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !healthy.Load() {
			w.WriteHeader(503)
			return
		}
		fake.handle(w, r)
	}))
	defer endpoint.Close()
	document := &contracts.RoutesDocument{Version: 1, ClaimMapping: identity.DefaultClaimMapping(), Servers: map[string]contracts.RouteServerEntry{"s": {URL: endpoint.URL, Expose: true, Transport: "http"}}}
	if err := n.applySnapshot(document); err != nil {
		t.Fatal(err)
	}
	if n.reg.Get("s").Status != registry.StatusError {
		t.Fatal("initial failed connection was not recorded")
	}
	publishedDocument := n.document
	healthy.Store(true)
	n.startMaintenanceWith(context.Background(), time.Hour, time.Hour, 10*time.Millisecond)
	defer n.stopMaintenance(context.Background())
	awaitMaintenance(t, func() bool { return n.reg.Get("s").Status == registry.StatusConnected })
	n.mu.RLock()
	same := n.document == publishedDocument
	n.mu.RUnlock()
	if !same {
		t.Fatal("reconnect replaced the document")
	}
}

func TestSlowRouteDoesNotBlockHealthyRouteOrPrematureReadiness(t *testing.T) {
	n := newTestNode(t, nil)
	fast := newFakeDownstream(t)
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-release:
			w.WriteHeader(503)
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	document := &contracts.RoutesDocument{Version: 1, ClaimMapping: identity.DefaultClaimMapping(), Servers: map[string]contracts.RouteServerEntry{"slow": {URL: slow.URL}, "fast": {URL: fast.srv.URL}}}
	done := make(chan error, 1)
	go func() { done <- n.applySnapshot(document) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("slow route did not start")
	}
	awaitMaintenance(t, func() bool { return len(fast.seenMethod("initialize")) > 0 })
	if n.reg.Get("fast") != nil {
		t.Fatal("prepared route leaked before generation publication")
	}
	if got := doServe(t, n, http.MethodGet, "/health/ready", "", nil).Code; got != 503 {
		t.Fatalf("first snapshot is not applied yet, readiness=%d", got)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := doServe(t, n, http.MethodGet, "/health/ready", "", nil).Code; got != 200 {
		t.Fatalf("applied snapshot readiness=%d", got)
	}
}
