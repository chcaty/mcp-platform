package node

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/config"
	"github.com/mcp-platform/gateway/internal/control"
	"github.com/mcp-platform/gateway/internal/registry"
)

func TestAuthorizationFreshnessDefaultPreservesDebugAndOptInRequiresProof(t *testing.T) {
	for _, bound := range []time.Duration{0, time.Minute} {
		t.Run(bound.String(), func(t *testing.T) {
			n := newTestNode(t, func(c *config.Config) { c.AuthorizationMaxStale = bound })
			downstream := newFakeDownstream(t)
			if err := n.applySnapshot(generationDoc(downstream.srv.URL, allAccess())); err != nil {
				t.Fatal(err)
			}
			result := doServe(t, n, http.MethodPost, "/mcp/s", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, nil)
			want := 200
			if bound > 0 {
				want = 503
			}
			if result.Code != want {
				t.Fatalf("status=%d want=%d body=%s", result.Code, want, result.Body.String())
			}
		})
	}
}

func TestVerifiedPolicyExpiresAndRecoversWithoutChangingDebugIdentity(t *testing.T) {
	n := newTestNode(t, func(c *config.Config) { c.AuthorizationMaxStale = 200 * time.Millisecond })
	downstream := newFakeDownstream(t)
	doc := generationDoc(downstream.srv.URL, allAccess())
	doc.GeneratedAt = time.Now().UTC().Format(time.RFC3339Nano)
	snapshot := contracts.GatewaySnapshot{APIVersion: contracts.GatewayControlAPIVersion, Kind: contracts.GatewaySnapshotKind, Revision: 1, Document: *doc}
	snapshot.ChecksumSHA256 = contracts.RoutesChecksum(doc)
	raw, _ := json.Marshal(snapshot)
	var unavailable atomic.Bool
	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/snapshot/stream" {
			w.WriteHeader(404)
			return
		}
		if unavailable.Load() {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}))
	defer manager.Close()
	n.controlClient = control.NewClient(manager.URL, n.cfg.LKGPath, "test", "", 10*time.Millisecond)
	if err := n.controlClient.Start(t.Context(), n.applySnapshot); err != nil {
		t.Fatal(err)
	}
	defer n.controlClient.Close()
	awaitMaintenance(t, func() bool { return !n.authorizationStale(time.Now()) })
	request := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"platform_get_current_user"}}`
	first := doServe(t, n, http.MethodPost, "/mcp/s", request, nil)
	if first.Code != 200 || !strings.Contains(first.Body.String(), "developer") {
		t.Fatalf("debug identity changed: %s", first.Body.String())
	}
	unavailable.Store(true)
	awaitMaintenance(t, func() bool { return n.authorizationStale(time.Now()) })
	if result := doServe(t, n, http.MethodPost, "/mcp/s", request, nil); result.Code != 503 {
		t.Fatalf("stale policy admitted request: %d", result.Code)
	}
	if result := doServe(t, n, http.MethodGet, "/health/ready", "", nil); result.Code != 503 {
		t.Fatal("stale opt-in replica stayed ready")
	}
	unavailable.Store(false)
	awaitMaintenance(t, func() bool { return !n.authorizationStale(time.Now()) })
	if result := doServe(t, n, http.MethodPost, "/mcp/s", request, nil); result.Code != 200 || !strings.Contains(result.Body.String(), "developer") {
		t.Fatalf("verified recovery lost debug identity: %s", result.Body.String())
	}
}

func TestReconnectKeepsPublishedIdentityWhileSameDocumentRevisionIsPending(t *testing.T) {
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	var healthy atomic.Bool
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !healthy.Load() {
			w.WriteHeader(503)
			return
		}
		downstream.handle(w, r)
	}))
	defer endpoint.Close()
	doc := generationDoc(endpoint.URL, allAccess())
	doc.GeneratedAt = time.Now().UTC().Format(time.RFC3339Nano)
	snapshot := contracts.GatewaySnapshot{APIVersion: contracts.GatewayControlAPIVersion, Kind: contracts.GatewaySnapshotKind, Revision: 1, Document: *doc, ChecksumSHA256: contracts.RoutesChecksum(doc)}
	first, _ := json.Marshal(snapshot)
	snapshot.Revision = 2
	second, _ := json.Marshal(snapshot)
	var newer atomic.Bool
	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/snapshot/stream" {
			w.WriteHeader(404)
			return
		}
		if newer.Load() {
			_, _ = w.Write(second)
		} else {
			_, _ = w.Write(first)
		}
	}))
	defer manager.Close()
	n.controlClient = control.NewClient(manager.URL, n.cfg.LKGPath, "test", "", 5*time.Millisecond)
	reconnected := make(chan control.PolicyIdentity, 1)
	if err := n.controlClient.Start(t.Context(), func(doc *contracts.RoutesDocument) error {
		if n.controlClient.DesiredRevision() == 1 {
			return n.applySnapshot(doc)
		}
		n.reconnectRoutes(t.Context())
		n.mu.RLock()
		policy := n.policyIdentity
		n.mu.RUnlock()
		select {
		case reconnected <- policy:
		default:
		}
		return errors.New("cancelled newer policy preparation")
	}); err != nil {
		t.Fatal(err)
	}
	defer n.controlClient.Close()
	awaitMaintenance(t, func() bool { return n.controlClient.CurrentRevision() == 1 })
	n.mu.RLock()
	applied := n.policyIdentity
	n.mu.RUnlock()
	healthy.Store(true)
	newer.Store(true)
	select {
	case identity := <-reconnected:
		if identity != applied || n.reg.Get("s").Status != registry.StatusConnected {
			t.Fatalf("reconnect inherited pending identity: %+v vs %+v", identity, applied)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pending apply did not run reconnect")
	}
}
