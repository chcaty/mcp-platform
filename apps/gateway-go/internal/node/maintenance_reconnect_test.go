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
