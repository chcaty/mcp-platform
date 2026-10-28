package registry

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestLoadRejectsPreCanceledContextWithoutMutatingRegistry(t *testing.T) {
	r := New(Options{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := r.Load(ctx, &contracts.PlatformConfig{MCPServers: map[string]contracts.McpServerConfig{"disabled": {Enabled: false}}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Load=%v", err)
	}
	if len(r.List()) != 0 {
		t.Fatal("pre-canceled load registered a route")
	}
	if err := r.CloseAll(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestLoadStopsTraversingConfigurationWhenConnectionIsCanceled(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var first sync.Once
	var probes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probes.Add(1)
		first.Do(func() { close(entered) })
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })
	r := New(Options{GatewayBaseURL: server.URL})
	t.Cleanup(func() { _ = r.CloseAll(context.Background()) })
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	config := &contracts.PlatformConfig{MCPServers: map[string]contracts.McpServerConfig{
		"one": {Enabled: true, Transport: "http"}, "two": {Enabled: true, Transport: "http"}, "three": {Enabled: true, Transport: "http"},
	}}
	done := make(chan error, 1)
	go func() { done <- r.Load(ctx, config) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("Load did not begin connection")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Load=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Load ignored cancellation")
	}
	if probes.Load() != 1 {
		t.Fatalf("canceled load made %d probes", probes.Load())
	}
}
