package node

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/identity"
	"github.com/mcp-platform/gateway/internal/control"
	"github.com/mcp-platform/gateway/internal/store"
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

func TestCloseRetainsDependenciesUntilPinnedRequestsExit(t *testing.T) {
	n := newTestNode(t, nil)
	tracked := &closeTrackingResources{LearnedResourceStore: n.learned}
	n.learned = tracked
	_, release := n.pinGeneration()
	t.Cleanup(release)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := n.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("close while a request is pinned = %v, want deadline", err)
	}
	if got := tracked.closes.Load(); got != 0 {
		t.Fatalf("closed shared resources while a request can still use them: %d", got)
	}
	release()
	ctx, finish := context.WithTimeout(context.Background(), time.Second)
	defer finish()
	if err := n.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := n.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tracked.closes.Load(); got != 1 {
		t.Fatalf("shared resources closed %d times, want once", got)
	}
}

func TestShutdownDeadlineCancelsActiveHTTPRequests(t *testing.T) {
	n := newTestNode(t, nil)
	entered, exited := make(chan struct{}), make(chan struct{})
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		close(exited)
	}))
	n.server = server.Config
	server.Start()
	t.Cleanup(server.Close)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		response, err := server.Client().Get(server.URL)
		if err == nil {
			_ = response.Body.Close()
		}
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("HTTP request did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := n.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown = %v, want deadline", err)
	}
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("HTTP shutdown timeout left the active connection alive")
	}
	<-finished
}

type closeTrackingResources struct {
	store.LearnedResourceStore
	closes atomic.Int32
}

func (s *closeTrackingResources) Close() error {
	s.closes.Add(1)
	return s.LearnedResourceStore.Close()
}

func TestStartRejectsRepeatedAndClosedNode(t *testing.T) {
	n := newTestNode(t, nil)
	if err := n.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := n.Start(context.Background()); err == nil {
		t.Fatal("repeated Start succeeded")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := n.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := n.Start(context.Background()); err == nil {
		t.Fatal("closed Node restarted")
	}
}
