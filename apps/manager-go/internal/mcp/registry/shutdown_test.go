package registry

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCloseAllCancelsGatewayProbes(t *testing.T) {
	for _, operation := range []string{"reload", "reconnect", "revision", "playground", "apps"} {
		t.Run(operation, func(t *testing.T) {
			entered, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var enteredOnce, canceledOnce sync.Once
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				_, _ = io.Copy(io.Discard, request.Body)
				enteredOnce.Do(func() { close(entered) })
				select {
				case <-request.Context().Done():
					canceledOnce.Do(func() { close(canceled) })
				case <-release:
					http.Error(w, "unavailable", http.StatusServiceUnavailable)
				}
			}))
			defer server.Close()
			defer close(release)
			r := New(Options{GatewayBaseURL: server.URL, ReconnectBackoff: []time.Duration{0}})
			config := contracts.McpServerConfig{Enabled: true, Transport: "http"}
			r.store(&registryEntry{snapshot: mcpstate.ServerSnapshot{
				ID: "route", Status: mcpstate.ServerConnected, Config: config, GatewayURL: server.URL,
			}})
			operationDone := make(chan error, 1)
			go func() {
				var err error
				switch operation {
				case "reload":
					_, err = r.Reload(context.Background(), "route", config)
				case "reconnect":
					r.scheduleReconnect("route")
				case "revision":
					err = r.WaitForRevision(context.Background(), 10, time.Minute)
				case "playground":
					_, err = r.WithAggregateUserClient(context.Background(), "", "", func(*mcpclient.Client) (any, error) {
						t.Error("operation ran after canceled connection")
						return nil, nil
					})
				case "apps":
					_, err = r.WithAppsSDKClient(context.Background(), "route", "", func(*mcp.ClientSession) (any, error) {
						t.Error("operation ran after canceled connection")
						return nil, nil
					})
				}
				operationDone <- err
			}()
			waitShutdownSignal(t, entered, "probe to reach Gateway")
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			closeDone := make(chan error, 1)
			go func() { closeDone <- r.CloseAll(ctx) }()
			if err := waitShutdownError(t, closeDone); err != nil {
				t.Fatalf("CloseAll did not cancel its probe: %v", err)
			}
			waitShutdownSignal(t, canceled, "Gateway request cancellation")
			if err := waitShutdownError(t, operationDone); operation != "reconnect" && !errors.Is(err, context.Canceled) {
				t.Fatalf("%s returned %v, want context.Canceled", operation, err)
			}
			r.mu.RLock()
			timers, gates := len(r.timers), len(r.gates)
			r.mu.RUnlock()
			if timers != 0 || gates != 0 {
				t.Fatalf("shutdown left timers=%d, route gates=%d", timers, gates)
			}
		})
	}
}

func TestCloseAllDeadlineKeepsWaitingForCallbacks(t *testing.T) {
	for _, operation := range []string{"reload", "reconnect", "remove"} {
		t.Run(operation, func(t *testing.T) {
			r := New(Options{ReconnectBackoff: []time.Duration{0}})
			entered, release := make(chan struct{}), make(chan struct{})
			var enteredOnce, releaseOnce sync.Once
			defer releaseOnce.Do(func() { close(release) })
			r.Subscribe(func() { enteredOnce.Do(func() { close(entered) }); <-release })
			operationDone := make(chan error, 1)
			go func() {
				var err error
				switch operation {
				case "reload":
					_, err = r.Reload(context.Background(), "route", contracts.McpServerConfig{})
				case "reconnect":
					r.store(&registryEntry{snapshot: mcpstate.ServerSnapshot{
						ID: "route", Config: contracts.McpServerConfig{Enabled: true, Transport: "stdio"},
					}})
					r.scheduleReconnect("route")
				case "remove":
					err = r.Remove(context.Background(), "route")
				}
				operationDone <- err
			}()
			waitShutdownSignal(t, entered, "change callback")
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			defer cancel()
			closeDone := make(chan error, 1)
			go func() { closeDone <- r.CloseAll(ctx) }()
			if err := waitShutdownError(t, closeDone); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("CloseAll returned %v before %s callback completed", err, operation)
			}
			canceledCtx, stop := context.WithCancel(context.Background())
			stop()
			if err := r.CloseAll(canceledCtx); !errors.Is(err, context.Canceled) {
				t.Fatalf("second CloseAll returned %v, want cancellation while cleanup is pending", err)
			}
			if _, err := r.Reload(context.Background(), "other", contracts.McpServerConfig{}); err == nil {
				t.Fatal("Reload succeeded after shutdown started")
			}
			releaseOnce.Do(func() { close(release) })
			if err := waitShutdownError(t, operationDone); err != nil {
				t.Fatal(err)
			}
			finalCtx, finalCancel := context.WithTimeout(context.Background(), time.Second)
			defer finalCancel()
			if err := r.CloseAll(finalCtx); err != nil {
				t.Fatalf("cleanup did not complete after callback returned: %v", err)
			}
			if err := r.Remove(finalCtx, "route"); err == nil {
				t.Fatal("Remove succeeded after shutdown")
			}
		})
	}
}

func TestCloseAllCancelsQueuedRouteChanges(t *testing.T) {
	for _, operation := range []string{"reload", "remove"} {
		t.Run(operation, func(t *testing.T) {
			r := New(Options{})
			unlock, err := r.lockRoute(context.Background(), "route")
			if err != nil {
				t.Fatal(err)
			}
			defer unlock()
			done := make(chan error, 1)
			go func() {
				if operation == "remove" {
					done <- r.Remove(context.Background(), "route")
					return
				}
				_, err := r.Reload(context.Background(), "route", contracts.McpServerConfig{})
				done <- err
			}()
			deadline := time.NewTimer(time.Second)
			defer deadline.Stop()
			tick := time.NewTicker(time.Millisecond)
			defer tick.Stop()
			for {
				r.mu.RLock()
				queued := r.gates["route"].refs == 2
				r.mu.RUnlock()
				if queued {
					break
				}
				select {
				case <-tick.C:
				case <-deadline.C:
					t.Fatal("route operation did not queue")
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if err := r.CloseAll(ctx); err != nil {
				t.Fatal(err)
			}
			if err := waitShutdownError(t, done); !errors.Is(err, context.Canceled) {
				t.Fatalf("queued %s returned %v", operation, err)
			}
		})
	}
}

func TestCloseAllRacesWithAdmissionAndReconnect(t *testing.T) {
	for range 20 {
		r := New(Options{ReconnectBackoff: []time.Duration{0}})
		r.store(&registryEntry{snapshot: mcpstate.ServerSnapshot{
			ID: "retry", Config: contracts.McpServerConfig{Enabled: true, Transport: "stdio"},
		}})
		r.scheduleReconnect("retry")
		start := make(chan struct{})
		var workers sync.WaitGroup
		for i := range 30 {
			workers.Go(func() {
				<-start
				switch i % 3 {
				case 0:
					_, _ = r.Reload(context.Background(), "route", contracts.McpServerConfig{})
				case 1:
					_ = r.Remove(context.Background(), "route")
				case 2:
					_ = r.CloseAll(context.Background())
				}
			})
		}
		close(start)
		workers.Wait()
		if err := r.CloseAll(t.Context()); err != nil {
			t.Fatal(err)
		}
		r.mu.RLock()
		timers, gates := len(r.timers), len(r.gates)
		r.mu.RUnlock()
		if timers != 0 || gates != 0 {
			t.Fatalf("shutdown leaked timers=%d, gates=%d", timers, gates)
		}
	}
}

func waitShutdownSignal(t *testing.T, signal <-chan struct{}, description string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", description)
	}
}

func waitShutdownError(t *testing.T, result <-chan error) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(2 * time.Second):
		t.Fatal("operation ignored shutdown deadline")
		return nil
	}
}
