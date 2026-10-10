package node

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/identity"
	"github.com/mcp-platform/gateway/internal/control"
)

func TestStartPreservesLKGClaimMapping(t *testing.T) {
	h := newJWKSHarness(t)
	n := newTestNode(t, h.configure)
	n.cfg.TaskOrphanGrace = 0
	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/snapshot/stream" {
			w.WriteHeader(404)
		} else {
			w.WriteHeader(304)
		}
	}))
	defer manager.Close()
	n.controlClient = control.NewClient(manager.URL, n.cfg.LKGPath, "test", "", time.Second)
	mapping := identity.DefaultClaimMapping()
	mapping.Username = "custom_username"
	snapshot := contracts.GatewaySnapshot{APIVersion: contracts.GatewayControlAPIVersion, Kind: contracts.GatewaySnapshotKind, Revision: 1,
		// A last-known-good document has to be one a real Manager could have
		// written: the shape check requires version 1, a string generatedAt, an
		// array of grants and an object of publications.
		Document: contracts.RoutesDocument{
			Version:      1,
			GeneratedAt:  "2024-01-01T00:00:00Z",
			Grants:       []contracts.AccessGrant{},
			ClaimMapping: mapping,
			Servers:      map[string]contracts.RouteServerEntry{},
			Publications: map[string]contracts.RouteToolPublication{},
		}}
	snapshot.ChecksumSHA256 = contracts.RoutesChecksum(&snapshot.Document)
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(n.cfg.LKGPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := n.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		closeCtx, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		if err := n.Close(closeCtx); err != nil {
			t.Error(err)
		}
	}()
	token := h.token(t, map[string]any{"preferred_username": "default-name", "custom_username": "mapped-name"})
	n.mu.RLock()
	authenticator := n.authenticator
	n.mu.RUnlock()
	result, err := authenticator.Authenticate(context.Background(), "Bearer "+token, "")
	if err != nil {
		t.Fatal(err)
	}
	if result.User.Username != "mapped-name" {
		t.Fatalf("username = %q, want LKG mapped-name", result.User.Username)
	}
}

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

func TestCloseWaitsForOrphanSweep(t *testing.T) {
	n := newTestNode(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := n.Start(ctx); err != nil {
		t.Fatal(err)
	}
	n.mu.RLock()
	done := n.orphanDone
	n.mu.RUnlock()
	if done == nil {
		t.Fatal("orphan task sweep was not started")
	}
	closeCtx, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	if err := n.Close(closeCtx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	default:
		t.Fatal("Close returned before the orphan task sweep exited")
	}
}

func TestOrphanSweepStopsWhenParentIsCanceled(t *testing.T) {
	n := newTestNode(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := n.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		closeCtx, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		if err := n.Close(closeCtx); err != nil {
			t.Error(err)
		}
	}()
	n.mu.RLock()
	done := n.orphanDone
	n.mu.RUnlock()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("parent cancellation did not stop the orphan task sweep")
	}
}
