package node

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/identity"
)

func TestInvalidSnapshotPreservesActiveIdentityAndDocument(t *testing.T) {
	n := newTestNode(t, nil)
	n.mu.RLock()
	previousAuth, previousDocument := n.authenticator, n.document
	n.mu.RUnlock()
	invalid := &contracts.RoutesDocument{Version: 2, Servers: map[string]contracts.RouteServerEntry{}}
	if err := n.applySnapshot(invalid); err == nil {
		t.Fatal("snapshot without a username mapping was accepted")
	}
	n.mu.RLock()
	defer n.mu.RUnlock()
	if n.authenticator != previousAuth || n.document != previousDocument {
		t.Fatal("invalid snapshot replaced the active identity or document")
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
