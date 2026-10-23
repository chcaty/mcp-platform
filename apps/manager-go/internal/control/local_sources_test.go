package control

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/catalog"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/localsources"
	"github.com/mcp-platform/manager/internal/runtime"
	"github.com/mcp-platform/manager/internal/servicecatalog"
)

// localProviderStub records the desired sets it was handed and answers with the
// URLs it was told to publish.
type localProviderStub struct {
	mu       sync.Mutex
	received [][]runtime.LocalProcessSource
	errors   map[string]error
	// fail, when set, makes Reconcile answer with it.
	fail error
}

type blockingLocalProvider struct {
	entered chan struct{}
	release chan struct{}
}

type stagedLocalProvider struct {
	firstReady chan struct{}
	release    chan struct{}
}

func (*stagedLocalProvider) Reconcile(context.Context, []runtime.LocalProcessSource) ([]runtime.LocalProcessSource, error) {
	return nil, errors.New("progressive reconciliation was not used")
}

func (*stagedLocalProvider) ReconcileError(string) error { return nil }

func (p *stagedLocalProvider) ReconcileWithProgress(ctx context.Context, sources []runtime.LocalProcessSource, onReady func(runtime.LocalProcessSource)) ([]runtime.LocalProcessSource, error) {
	active := make([]runtime.LocalProcessSource, 0, len(sources))
	for index, source := range sources {
		source.URL = "http://127.0.0.1:4711" + source.Spec.McpPath
		onReady(source)
		active = append(active, source)
		if index == 0 {
			close(p.firstReady)
			select {
			case <-p.release:
			case <-ctx.Done():
				return active, ctx.Err()
			}
		}
	}
	return active, nil
}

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
	host := localsources.New(localsources.Options{Directory: root, Provider: provider, Registry: registry})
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

func (p *blockingLocalProvider) Reconcile(ctx context.Context, _ []runtime.LocalProcessSource) ([]runtime.LocalProcessSource, error) {
	close(p.entered)
	select {
	case <-p.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return nil, nil
}

func (*blockingLocalProvider) ReconcileError(string) error { return nil }

func TestLocalSourceHostExposesDiscoveredSourceWhileStarting(t *testing.T) {
	root := t.TempDir()
	writeLocalSource(t, root, "weather", "id: weather\nruntime:\n  port: 8080\ndevelopment:\n  startCommand: [run]\n")
	provider := &blockingLocalProvider{entered: make(chan struct{}), release: make(chan struct{})}
	host := localsources.New(localsources.Options{Directory: root, Provider: provider})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serviceCatalog := servicecatalog.New(database.NewFileDocStore(
		filepath.Join(t.TempDir(), "services.json"),
		servicecatalog.CreateDefault, servicecatalog.NormalizeDocument))
	if err := serviceCatalog.Load(ctx); err != nil {
		t.Fatalf("Load catalog: %v", err)
	}
	plane := NewControlPlane(PlaneOptions{ServiceCatalog: serviceCatalog, LocalSources: host})
	host.SetCatalogRefresh(func() error { return plane.reconcileCatalog(ctx) })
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

func (s *localProviderStub) Reconcile(_ context.Context, sources []runtime.LocalProcessSource) ([]runtime.LocalProcessSource, error) {
	s.mu.Lock()
	s.received = append(s.received, append([]runtime.LocalProcessSource(nil), sources...))
	s.mu.Unlock()
	if s.fail != nil {
		return nil, s.fail
	}
	active := make([]runtime.LocalProcessSource, 0, len(sources))
	for _, source := range sources {
		if !source.Enabled {
			continue
		}
		source.URL = "http://127.0.0.1:4711" + source.Spec.McpPath
		active = append(active, source)
	}
	return active, nil
}

func (s *localProviderStub) ReconcileError(serviceID string) error { return s.errors[serviceID] }

func (s *localProviderStub) desiredSets() [][]runtime.LocalProcessSource {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]runtime.LocalProcessSource(nil), s.received...)
}

// writeLocalSource creates one discoverable source directory.
func writeLocalSource(t *testing.T, root, id, manifest string) {
	t.Helper()
	directory := filepath.Join(root, id)
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "Dockerfile"), []byte("FROM scratch\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "mcp.yaml"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
}

// fakeSourceRegistry records registration changes.
type fakeSourceRegistry struct {
	mu          sync.Mutex
	reloads     map[string]contracts.McpServerConfig
	reloadCount map[string]int
	removed     []string
	removeErr   error
}

func (r *fakeSourceRegistry) Reload(_ context.Context, id string, config contracts.McpServerConfig) (*ServerSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reloads[id] = config
	if r.reloadCount == nil {
		r.reloadCount = map[string]int{}
	}
	r.reloadCount[id]++
	return &ServerSnapshot{ID: id, Config: config}, nil
}

func (r *fakeSourceRegistry) countReloads(id string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reloadCount[id]
}

func (r *fakeSourceRegistry) Remove(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.removeErr != nil {
		return r.removeErr
	}
	delete(r.reloads, id)
	r.removed = append(r.removed, id)
	return nil
}

func (r *fakeSourceRegistry) registered() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := make([]string, 0, len(r.reloads))
	for id := range r.reloads {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (r *fakeSourceRegistry) removedIDs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.removed...)
}

// localSourceHarness wires a host over a stub provider and a recording registry.
type localSourceHarness struct {
	host      *localsources.Host
	provider  *localProviderStub
	registry  *fakeSourceRegistry
	config    *database.ConfigStore
	overrides *runtime.LocalRuntimeConfigStore
	publishes int
	catalogs  int
	synced    map[string]contracts.McpServerConfig
}

func newLocalSourceHarness(t *testing.T, root string) *localSourceHarness {
	t.Helper()
	harness := &localSourceHarness{
		provider: &localProviderStub{errors: map[string]error{}},
		registry: &fakeSourceRegistry{reloads: map[string]contracts.McpServerConfig{}},
	}
	configStore := database.NewFileConfigStore(filepath.Join(t.TempDir(), "config.json"))
	if _, err := configStore.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	harness.config = configStore
	overrides := runtime.NewLocalRuntimeConfigStore(database.NewFileDocStore(
		filepath.Join(t.TempDir(), "overrides.json"),
		runtime.CreateDefaultLocalRuntimeConfig, runtime.NormalizeLocalRuntimeConfig))
	if err := overrides.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	harness.overrides = overrides
	return harness
}

func (h *localSourceHarness) reconcile(t *testing.T, ctx context.Context) map[string]contracts.McpServerConfig {
	t.Helper()
	configs, err := h.host.Reconcile(ctx)
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	return configs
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
	harness.host = localsources.New(localsources.Options{
		Directory:      root,
		Provider:       harness.provider,
		Registry:       harness.registry,
		Config:         harness.config,
		Overrides:      harness.overrides,
		Publish:        func(context.Context) error { harness.publishes++; return nil },
		RefreshCatalog: func() error { harness.catalogs++; return nil },
		OnSynced: func(_ map[string]catalog.DiscoveredSource, configs map[string]contracts.McpServerConfig) {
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
	if spec.McpPath != "/rpc" {
		t.Errorf("mcpPath = %q, want the manifest path", spec.McpPath)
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
