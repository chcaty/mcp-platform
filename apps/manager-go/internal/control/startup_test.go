package control

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	gatewaypublish "github.com/mcp-platform/manager/internal/gateway/publish"
	mcpregistry "github.com/mcp-platform/manager/internal/mcp/registry"
	configstore "github.com/mcp-platform/manager/internal/storage/config"
)

func TestPreparePublishesBeforeAnyRemoteConnectionAndRestoreCanCancel(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var probes atomic.Int32
	var first sync.Once
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probes.Add(1)
		first.Do(func() { close(entered) })
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(remote.Close)
	t.Cleanup(func() { close(release) })
	config := configstore.NewFile(filepath.Join(t.TempDir(), "config.json"))
	if _, err := config.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := config.SetServer(t.Context(), "slow", contracts.McpServerConfig{URL: "http://downstream/mcp", Transport: "http", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	registry := mcpregistry.New(mcpregistry.Options{GatewayBaseURL: remote.URL})
	t.Cleanup(func() { _ = registry.CloseAll(context.Background()) })
	publisher := gatewaypublish.NewPublisher(nil)
	plane := New(Options{Config: config, Registry: registry, Gateway: publisher})
	if plane.Restoring() {
		t.Fatal("standalone plane unexpectedly rejects writes")
	}
	if err := plane.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	if probes.Load() != 0 {
		t.Fatal("preparation contacted the unavailable Gateway")
	}
	snapshot := publisher.Current()
	if snapshot == nil || snapshot.Document.Servers["slow"].URL != "http://downstream/mcp" {
		t.Fatalf("initial route snapshot missing before connection: %+v", snapshot)
	}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- plane.Restore(ctx) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("runtime recovery did not begin")
	}
	if !plane.Restoring() {
		t.Fatal("management writes were admitted during recovery")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Restore error=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("runtime recovery ignored application cancellation")
	}
	if !plane.Restoring() {
		t.Fatal("failed recovery admitted mutations")
	}
}

func TestSuccessfulRestoreReleasesManagementGate(t *testing.T) {
	plane := New(Options{})
	if err := plane.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !plane.Restoring() {
		t.Fatal("Prepare did not gate mutations")
	}
	if err := plane.Restore(t.Context()); err != nil {
		t.Fatal(err)
	}
	if plane.Restoring() {
		t.Fatal("completed recovery still rejects mutations")
	}
}
