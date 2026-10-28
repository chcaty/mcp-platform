package control

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	localhosting "github.com/mcp-platform/manager/internal/hosting/local"
	"github.com/mcp-platform/manager/internal/servicecatalog"
	mcpsource "github.com/mcp-platform/manager/internal/source"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

func TestLocalSourceHostPublishesEachReadyService(t *testing.T) {
	root := t.TempDir()
	for _, id := range []string{"alpha", "beta"} {
		writeLocalSource(t, root, id, "id: "+id+"\nruntime:\n  port: 8080\ndevelopment:\n  startCommand: [run]\n")
	}
	provider := &stagedLocalProvider{firstReady: make(chan struct{}), release: make(chan struct{})}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(provider.release) }) }
	defer release()
	registry := &fakeSourceRegistry{reloads: map[string]contracts.McpServerConfig{}}
	host := localhosting.New(localhosting.Options{Directory: root, Supervisor: provider, Registry: registry})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := host.Reconcile(ctx); done <- err }()
	select {
	case <-provider.firstReady:
	case <-time.After(5 * time.Second):
		t.Fatal("first source did not become ready")
	}
	if got := registry.registered(); len(got) != 1 || got[0] != "alpha" {
		t.Fatalf("registered while beta is starting = %v, want alpha", got)
	}
	if _, ok := host.Configs()["alpha"]; !ok {
		t.Fatal("alpha must be published before beta finishes")
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := registry.registered(); len(got) != 2 {
		t.Fatalf("registered after both sources are ready = %v", got)
	}
	for _, id := range []string{"alpha", "beta"} {
		if count := registry.countReloads(id); count != 1 {
			t.Errorf("%s reloaded %d times during progressive publication, want once", id, count)
		}
	}
}

func TestLocalSourceHostExposesDiscoveredSourceWhileStarting(t *testing.T) {
	root := t.TempDir()
	writeLocalSource(t, root, "weather", "id: weather\nruntime:\n  port: 8080\ndevelopment:\n  startCommand: [run]\n")
	provider := &blockingLocalProvider{entered: make(chan struct{}), release: make(chan struct{})}
	host := localhosting.New(localhosting.Options{Directory: root, Supervisor: provider})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serviceCatalog := servicecatalog.New(docstore.NewFile(
		filepath.Join(t.TempDir(), "services.json"),
		servicecatalog.CreateDefault, servicecatalog.NormalizeDocument))
	if err := serviceCatalog.Load(ctx); err != nil {
		t.Fatalf("Load catalog: %v", err)
	}
	plane := New(Options{ServiceCatalog: serviceCatalog, LocalSources: host})
	host.SetCatalogRefresh(func() error { return plane.RefreshCatalog(ctx) })
	done := make(chan error, 1)
	go func() { _, err := host.Reconcile(ctx); done <- err }()
	<-provider.entered
	if _, ok := host.Sources()["weather"]; !ok {
		t.Error("discovered source must be visible while its process is preparing")
	}
	entry, ok := findServiceEntry(serviceCatalog.List(), "weather")
	if !ok || entry.ObservedState != contracts.ObservedStarting {
		t.Errorf("catalog entry = %+v, found = %t; want weather starting", entry, ok)
	}
	close(provider.release)
	if err := <-done; err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
}

// TestLocalSourceHostPublishesDiscoveredServices pins the whole local hosting
// path: discovery carries the start command, the supervisor is handed the
// desired set, and the endpoint it published is what the Manager registers and
// publishes.
func TestLocalSourceHostPublishesDiscoveredServices(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	writeLocalSource(t, root, "weather", strings.Join([]string{
		"id: weather",
		"displayName: Weather",
		"runtime:",
		"  port: 8080",
		"  mcpPath: /rpc",
		"development:",
		"  startCommand:",
		"    - python",
		"    - server.py",
		"",
	}, "\n"))

	harness := newLocalSourceHarness(t, root)
	harness.host = localhosting.New(localhosting.Options{
		Directory:      root,
		Supervisor:     harness.provider,
		Registry:       harness.registry,
		Config:         harness.config,
		Overrides:      harness.overrides,
		Publish:        func(context.Context) error { harness.publishes++; return nil },
		RefreshCatalog: func() error { harness.catalogs++; return nil },
		OnSynced: func(_ map[string]mcpsource.LocalService, configs map[string]contracts.McpServerConfig) {
			harness.synced = configs
		},
	})

	configs := harness.reconcile(t, ctx)
	config, ok := configs["weather"]
	if !ok {
		t.Fatalf("configs = %+v, want the discovered service", configs)
	}
	if config.DisplayName != "Weather" || config.Transport != "http" {
		t.Errorf("config = %+v, want the manifest display name over http", config)
	}
	// The published URL is the supervised endpoint, not the placeholder port.
	if config.URL != "http://127.0.0.1:4711/rpc" {
		t.Errorf("url = %q, want the supervised endpoint", config.URL)
	}
	// The start command reached the supervisor.
	sets := harness.provider.desiredSets()
	if len(sets) != 1 || len(sets[0]) != 1 {
		t.Fatalf("desired sets = %+v, want one service", sets)
	}
	spec := sets[0][0].Spec
	if len(spec.Command) != 2 || spec.Command[0] != "python" {
		t.Errorf("command = %v, want the manifest start command", spec.Command)
	}
	if spec.MCPPath != "/rpc" {
		t.Errorf("mcpPath = %q, want the manifest path", spec.MCPPath)
	}
	if harness.publishes != 1 || harness.catalogs != 2 {
		t.Errorf("publishes = %d, catalogs = %d; want discovery and ready-state catalog updates", harness.publishes, harness.catalogs)
	}
	if len(harness.synced) != 1 {
		t.Errorf("the synced callback saw %+v", harness.synced)
	}
	if registered := harness.registry.registered(); len(registered) != 1 || registered[0] != "weather" {
		t.Errorf("registered = %v, want the discovered service in the runtime registry", registered)
	}
	// The registered config is the supervised endpoint, so /api/servers and the
	// Console's status view address the process that is actually running.
	if config := harness.registry.reloads["weather"]; config.URL != "http://127.0.0.1:4711/rpc" {
		t.Errorf("registered url = %q, want the supervised endpoint", config.URL)
	}
}
