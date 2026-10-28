package node

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/control"
)

func TestLivenessServesWhileLKGConnectsUnavailableDownstream(t *testing.T) {
	_, address, _ := startNodeWithBlockedLKG(t)
	client := http.Client{Timeout: 250 * time.Millisecond}
	for _, endpoint := range []struct {
		path   string
		status int
	}{
		{path: "/health/live", status: http.StatusOK},
		{path: "/health/ready", status: http.StatusServiceUnavailable},
	} {
		response, err := client.Get(address + endpoint.path)
		if err != nil {
			t.Fatalf("LKG connection blocked %s: %v", endpoint.path, err)
		}
		_ = response.Body.Close()
		if response.StatusCode != endpoint.status {
			t.Fatalf("%s status=%d, want %d", endpoint.path, response.StatusCode, endpoint.status)
		}
	}
}

func TestCloseCancelsSynchronousLKGStartup(t *testing.T) {
	n, address, started := startNodeWithBlockedLKG(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := n.Close(ctx); err != nil {
		t.Fatalf("Close did not cancel LKG initialization: %v", err)
	}
	select {
	case err := <-started:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Start returned %v, want cancellation", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close left Start running")
	}
	client := http.Client{Timeout: time.Second}
	response, err := client.Get(address + "/health/live")
	if err == nil {
		_ = response.Body.Close()
		t.Fatal("startup listener remained open after Close")
	}
}

func TestStartKeepsControlSubscriptionAlive(t *testing.T) {
	manager := newFakeManager(t)
	downstream := newFakeDownstream(t)
	snapshot := routeSnapshot(t, 1, downstream.srv.URL)
	manager.scriptStream(1)
	n := newTestNode(t, nil)
	n.controlClient = control.NewClient(manager.srv.URL, n.cfg.LKGPath, "startup", "", 10*time.Millisecond)
	if err := n.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Publish after Start returns so this requires a live subscription rather
	// than a callback that happened to complete during startup.
	manager.publish(snapshot)
	waitNode(t, func() bool { return n.controlClient.CurrentRevision() == 1 }, "snapshot after Start returned")
}

func TestFailedStartCanBeClosed(t *testing.T) {
	for _, failure := range []string{"authenticator", "listener"} {
		t.Run(failure, func(t *testing.T) {
			n := newTestNode(t, nil)
			wantError := "build authenticator:"
			if failure == "authenticator" {
				n.cfg.AuthMode = "invalid"
			} else {
				listener, err := net.Listen("tcp", "0.0.0.0:0")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = listener.Close() })
				n.cfg.Port = listener.Addr().(*net.TCPAddr).Port
				wantError = "listen for Gateway:"
			}
			if err := n.Start(t.Context()); err == nil || !strings.HasPrefix(err.Error(), wantError) {
				t.Fatalf("Start returned %v, want %s", err, wantError)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if err := n.Close(ctx); err != nil {
				t.Fatal(err)
			}
			if err := n.Start(t.Context()); err == nil {
				t.Fatal("closed failed instance restarted")
			}
		})
	}
}

func startNodeWithBlockedLKG(t *testing.T) (*Node, string, <-chan error) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	peer := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(entered) })
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(peer.Close)
	t.Cleanup(func() { close(release) })
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	n := newTestNode(t, nil)
	n.cfg.Port = port
	n.cfg.TaskOrphanGrace = 0
	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }))
	t.Cleanup(manager.Close)
	n.controlClient = control.NewClient(manager.URL, n.cfg.LKGPath, "startup", "", time.Second)
	document := generationDoc(peer.URL, allAccess())
	document.GeneratedAt = "2026-10-28T00:00:00Z"
	snapshot := contracts.GatewaySnapshot{APIVersion: contracts.GatewayControlAPIVersion, Kind: contracts.GatewaySnapshotKind, Revision: 1, Document: *document, ChecksumSHA256: contracts.RoutesChecksum(document)}
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(n.cfg.LKGPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	started := make(chan error, 1)
	finished := make(chan struct{})
	go func() { defer close(finished); started <- n.Start(ctx) }()
	t.Cleanup(func() { cancel(); <-finished })
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("LKG did not begin downstream connection")
	}
	return n, "http://127.0.0.1:" + strconv.Itoa(port), started
}
