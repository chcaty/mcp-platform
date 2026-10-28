package registry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
)

func TestReloadAndRemoveWaitForAnEarlierConnection(t *testing.T) {
	for _, operation := range []string{"disable", "remove"} {
		t.Run(operation, func(t *testing.T) {
			t.Setenv("GATEWAY_CONNECT_TIMEOUT_MS", "1")
			entered := make(chan struct{})
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				select {
				case <-entered:
				default:
					close(entered)
				}
				<-release
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
			}))
			defer server.Close()
			r := New(Options{GatewayBaseURL: server.URL, ReconnectBackoff: []time.Duration{time.Hour}})
			firstDone := make(chan error, 1)
			go func() {
				_, err := r.Reload(context.Background(), "route", contracts.McpServerConfig{Enabled: true, Transport: "http"})
				firstDone <- err
			}()
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("first connection did not reach Gateway")
			}
			secondStarted := make(chan struct{})
			secondDone := make(chan error, 1)
			go func() {
				close(secondStarted)
				if operation == "remove" {
					secondDone <- r.Remove(context.Background(), "route")
					return
				}
				_, err := r.Reload(context.Background(), "route", contracts.McpServerConfig{Enabled: false})
				secondDone <- err
			}()
			<-secondStarted
			select {
			case err := <-secondDone:
				t.Fatalf("%s completed before the earlier connection: %v", operation, err)
			case <-time.After(20 * time.Millisecond):
			}
			close(release)
			if err := <-firstDone; err != nil {
				t.Fatal(err)
			}
			if err := <-secondDone; err != nil {
				t.Fatal(err)
			}
			snapshot, ok := r.Get("route")
			if operation == "remove" && ok {
				t.Fatalf("removed route reappeared: %+v", snapshot)
			}
			if operation == "disable" && (!ok || snapshot.Status != mcpstate.ServerDisabled) {
				t.Fatalf("older reload overwrote disabled route: %+v", snapshot)
			}
			_ = r.CloseAll(context.Background())
		})
	}
}

func TestReloadOfAnotherRouteDoesNotWaitForConnection(t *testing.T) {
	t.Setenv("GATEWAY_CONNECT_TIMEOUT_MS", "1")
	entered := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case <-entered:
		default:
			close(entered)
		}
		<-release
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	r := New(Options{GatewayBaseURL: server.URL, ReconnectBackoff: []time.Duration{time.Hour}})
	firstDone := make(chan struct{})
	go func() {
		_, _ = r.Reload(context.Background(), "slow", contracts.McpServerConfig{Enabled: true, Transport: "http"})
		close(firstDone)
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("slow connection did not reach Gateway")
	}
	otherDone := make(chan error, 1)
	go func() {
		_, err := r.Reload(context.Background(), "ready", contracts.McpServerConfig{Enabled: false})
		otherDone <- err
	}()
	select {
	case err := <-otherDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("unrelated route was blocked by the slow connection")
	}
	close(release)
	<-firstDone
	_ = r.CloseAll(context.Background())
}

func TestWaitingReloadHonorsCancellation(t *testing.T) {
	r := New(Options{})
	unlock, err := r.lockRoute(context.Background(), "route")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.Reload(ctx, "route", contracts.McpServerConfig{Enabled: false}); err != context.Canceled {
		t.Fatalf("canceled reload returned %v", err)
	}
	unlock()
	r.mu.RLock()
	remaining := len(r.gates)
	r.mu.RUnlock()
	if remaining != 0 {
		t.Fatalf("route gate leaked after cancellation: %d", remaining)
	}
}
