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
	host := NewLocalSourceHost(LocalSourceHostOptions{Directory: root, Provider: provider, Registry: registry})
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
	host := NewLocalSourceHost(LocalSourceHostOptions{Directory: root, Provider: provider})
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
	host      *LocalSourceHost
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
	harness.host = NewLocalSourceHost(LocalSourceHostOptions{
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

// TestLocalSourceHostDropsRegistrationsOfRemovedSources pins the other half of
// the synchronization: a directory that disappears takes its registration with
// it, or /api/servers would keep listing an endpoint nobody supervises.
func TestLocalSourceHostDropsRegistrationsOfRemovedSources(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	writeLocalSource(t, root, "alpha", "id: alpha\nruntime:\n  port: 8080\ndevelopment:\n  startCommand:\n    - run\n")
	writeLocalSource(t, root, "beta", "id: beta\nruntime:\n  port: 8080\ndevelopment:\n  startCommand:\n    - run\n")

	harness := newLocalSourceHarness(t, root)
	harness.host = NewLocalSourceHost(LocalSourceHostOptions{
		Directory: root, Provider: harness.provider, Registry: harness.registry, Config: harness.config,
	})
	harness.reconcile(t, ctx)
	if registered := harness.registry.registered(); len(registered) != 2 {
		t.Fatalf("registered = %v, want both services", registered)
	}

	if err := os.RemoveAll(filepath.Join(root, "alpha")); err != nil {
		t.Fatal(err)
	}
	harness.reconcile(t, ctx)
	if registered := harness.registry.registered(); len(registered) != 1 || registered[0] != "beta" {
		t.Fatalf("registered = %v, want only beta", registered)
	}
	if removed := harness.registry.removedIDs(); len(removed) != 1 || removed[0] != "alpha" {
		t.Fatalf("removed = %v, want alpha", removed)
	}
}

// TestLocalSourceHostLeavesConfiguredServicesAlone pins that a discovered id the
// operator also configured by hand is never registered from here: the platform
// configuration owns it, and a second registration would race the operator's own
// definition.
func TestLocalSourceHostLeavesConfiguredServicesAlone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	writeLocalSource(t, root, "weather", "id: weather\nruntime:\n  port: 8080\ndevelopment:\n  startCommand:\n    - run\n")

	harness := newLocalSourceHarness(t, root)
	if err := harness.config.SetServer(ctx, "weather", contracts.McpServerConfig{
		DisplayName: "Configured", Transport: "http", URL: "https://weather.internal/mcp", Enabled: true,
	}); err != nil {
		t.Fatalf("SetServer: %v", err)
	}
	harness.host = NewLocalSourceHost(LocalSourceHostOptions{
		Directory: root, Provider: harness.provider, Registry: harness.registry, Config: harness.config,
	})
	harness.reconcile(t, ctx)
	if registered := harness.registry.registered(); len(registered) != 0 {
		t.Fatalf("registered = %v, want the configured id left to the platform configuration", registered)
	}
}

// TestLocalSourceHostAppliesConsoleOverrides pins that the Console's environment
// overrides reach the child's spec, including the `remove` kind.
func TestLocalSourceHostAppliesConsoleOverrides(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	writeLocalSource(t, root, "weather", strings.Join([]string{
		"id: weather",
		"runtime:",
		"  port: 8080",
		"development:",
		"  startCommand:",
		"    - run",
		"  env:",
		"    KEEP: from-manifest",
		"    DROP: from-manifest",
		"",
	}, "\n"))

	harness := newLocalSourceHarness(t, root)
	if err := harness.overrides.Set(ctx, "weather", contracts.DeploymentEnvOverrides{
		"ADDED": {Kind: "literal", Value: "from-console"},
		"KEEP":  {Kind: "literal", Value: "from-console"},
		"DROP":  {Kind: "remove"},
	}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	harness.host = NewLocalSourceHost(LocalSourceHostOptions{
		Directory: root, Provider: harness.provider, Config: harness.config, Overrides: harness.overrides,
	})

	harness.reconcile(t, ctx)
	sets := harness.provider.desiredSets()
	if len(sets) != 1 {
		t.Fatalf("desired sets = %+v", sets)
	}
	environment := sets[0][0].Spec.Env
	if environment["ADDED"] != "from-console" || environment["KEEP"] != "from-console" {
		t.Errorf("env = %v, want the Console values applied", environment)
	}
	if _, present := environment["DROP"]; present {
		t.Errorf("env = %v, want the removed key gone", environment)
	}
}

// TestLocalSourceHostKeepsThePlatformConfigurationAuthoritative pins the
// precedence rule: an id the operator configured by hand is never taken over by
// a discovered service.
func TestLocalSourceHostKeepsThePlatformConfigurationAuthoritative(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	writeLocalSource(t, root, "weather", "id: weather\nruntime:\n  port: 8080\ndevelopment:\n  startCommand:\n    - run\n")

	harness := newLocalSourceHarness(t, root)
	if err := harness.config.SetServer(ctx, "weather", contracts.McpServerConfig{
		DisplayName: "Configured Weather", Transport: "http", URL: "https://weather.internal/mcp", Enabled: true,
	}); err != nil {
		t.Fatalf("SetServer: %v", err)
	}
	harness.host = NewLocalSourceHost(LocalSourceHostOptions{
		Directory: root, Provider: harness.provider, Config: harness.config,
	})

	// The route merge is asserted through ConfigRoutes here: the host must not
	// publish its own entry for a configured id, and the publish path gives the
	// configuration priority anyway.
	harness.reconcile(t, ctx)
	config := harness.config.Get()
	servers := ConfigRoutes(config)
	if servers["weather"].URL != "https://weather.internal/mcp" {
		t.Fatalf("servers = %+v, want the configured endpoint", servers["weather"])
	}
}

// TestLocalSourceHostReportsDiscoveryAndSupervisorFailures pins the failure
// contract: neither a broken source tree nor a failing supervisor is fatal, and
// both are reported.
func TestLocalSourceHostReportsDiscoveryAndSupervisorFailures(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	writeLocalSource(t, root, "weather", "id: weather\nruntime:\n  port: 8080\ndevelopment:\n  startCommand:\n    - run\n")

	harness := newLocalSourceHarness(t, root)
	harness.provider.fail = errors.New("supervisor is unavailable")
	harness.host = NewLocalSourceHost(LocalSourceHostOptions{
		Directory: root, Provider: harness.provider, Config: harness.config,
	})
	if _, err := harness.host.Reconcile(ctx); err == nil {
		t.Fatal("a supervisor failure must be reported")
	}

	// A host without a supervisor cannot host anything, and says so.
	empty := NewLocalSourceHost(LocalSourceHostOptions{Directory: root})
	if _, err := empty.Reconcile(ctx); err == nil {
		t.Fatal("a host without a supervisor must refuse to reconcile")
	}

	// The last known set survives a failure, so a transient error does not blank
	// the Console.
	harness.provider.fail = nil
	if _, err := harness.host.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	before := harness.host.Configs()
	harness.provider.fail = errors.New("supervisor is unavailable again")
	if _, err := harness.host.Reconcile(ctx); err == nil {
		t.Fatal("the second failure must be reported too")
	}
	after := harness.host.Configs()
	if len(after) != len(before) {
		t.Fatalf("configs = %+v, want the previous set kept", after)
	}
}

// TestLocalSourceHostKeepsAServiceFailureIsolated pins that one service failing
// leaves the others registered.
func TestLocalSourceHostKeepsAServiceFailureIsolated(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	writeLocalSource(t, root, "alpha", "id: alpha\nruntime:\n  port: 8080\ndevelopment:\n  startCommand:\n    - run\n")
	writeLocalSource(t, root, "beta", "id: beta\nruntime:\n  port: 8080\ndevelopment:\n  startCommand:\n    - run\n")

	harness := newLocalSourceHarness(t, root)
	harness.provider.errors["alpha"] = errors.New("alpha failed to start")
	harness.host = NewLocalSourceHost(LocalSourceHostOptions{
		Directory: root, Provider: harness.provider, Config: harness.config,
	})
	configs := harness.reconcile(t, ctx)
	if len(configs) != 2 {
		t.Fatalf("configs = %+v, want both services published", configs)
	}
	if err := harness.host.ServiceError("alpha"); err == nil {
		t.Fatal("the failing service must report its error")
	}
	if err := harness.host.ServiceError("beta"); err != nil {
		t.Fatalf("beta error = %v, want none", err)
	}
}

func TestLocalSourceHostRetriesFailedPublicationAndRemoval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	writeLocalSource(t, root, "weather", "id: weather\nruntime:\n  port: 8080\ndevelopment:\n  startCommand:\n    - run\n")
	harness := newLocalSourceHarness(t, root)
	publishErr := errors.New("gateway unavailable")
	publishAttempts := 0
	harness.host = NewLocalSourceHost(LocalSourceHostOptions{
		Directory: root, Provider: harness.provider, Registry: harness.registry,
		Publish: func(context.Context) error {
			publishAttempts++
			if publishAttempts == 1 {
				return publishErr
			}
			return nil
		},
	})
	if _, err := harness.host.Reconcile(ctx); !errors.Is(err, publishErr) {
		t.Fatalf("first reconcile error = %v, want publication failure", err)
	}
	if _, err := harness.host.Reconcile(ctx); err != nil {
		t.Fatalf("publication retry: %v", err)
	}
	catalogErr := errors.New("catalog unavailable")
	harness.host.SetCatalogRefresh(func() error { return catalogErr })
	if _, err := harness.host.Reconcile(ctx); !errors.Is(err, catalogErr) {
		t.Fatalf("catalog refresh error = %v, want failure", err)
	}
	harness.host.SetCatalogRefresh(nil)

	harness.registry.removeErr = errors.New("registry unavailable")
	if err := os.RemoveAll(filepath.Join(root, "weather")); err != nil {
		t.Fatal(err)
	}
	if _, err := harness.host.Reconcile(ctx); err == nil || !strings.Contains(err.Error(), "registry unavailable") {
		t.Fatalf("removal error = %v, want registry failure", err)
	}
	if got := harness.registry.registered(); len(got) != 1 {
		t.Fatalf("registered after failed removal = %v, want weather", got)
	}
	harness.registry.removeErr = nil
	if _, err := harness.host.Reconcile(ctx); err != nil {
		t.Fatalf("removal retry: %v", err)
	}
	if got := harness.registry.registered(); len(got) != 0 {
		t.Fatalf("registered after retry = %v, want none", got)
	}
}

func TestLocalSourceHostReloadsOnlyChangedLocalRegistration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	manifest := "id: weather\ndisplayName: Weather\nruntime:\n  port: 8080\ndevelopment:\n  startCommand: [run]\n"
	writeLocalSource(t, root, "weather", manifest)
	harness := newLocalSourceHarness(t, root)
	harness.host = NewLocalSourceHost(LocalSourceHostOptions{
		Directory: root, Provider: harness.provider, Registry: harness.registry, Config: harness.config,
	})
	harness.reconcile(t, ctx)
	harness.reconcile(t, ctx)
	if count := harness.registry.countReloads("weather"); count != 1 {
		t.Fatalf("unchanged source reloads = %d, want 1", count)
	}

	writeLocalSource(t, root, "weather", strings.Replace(manifest, "Weather", "Weather Updated", 1))
	harness.reconcile(t, ctx)
	if count := harness.registry.countReloads("weather"); count != 2 {
		t.Fatalf("changed source reloads = %d, want 2", count)
	}

	if err := harness.config.SetServer(ctx, "weather", contracts.McpServerConfig{
		DisplayName: "Operator Weather", Transport: "http", URL: "https://weather.example/mcp", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	harness.reconcile(t, ctx)
	if count := harness.registry.countReloads("weather"); count != 2 {
		t.Fatalf("operator-owned service reloads = %d, want 2", count)
	}
	if err := harness.config.DeleteServer(ctx, "weather"); err != nil {
		t.Fatal(err)
	}
	harness.reconcile(t, ctx)
	if count := harness.registry.countReloads("weather"); count != 3 {
		t.Fatalf("restored local service reloads = %d, want 3", count)
	}
}
