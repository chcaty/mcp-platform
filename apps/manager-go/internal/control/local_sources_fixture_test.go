package control

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"

	"github.com/mcp-platform/contracts"
	localhosting "github.com/mcp-platform/manager/internal/hosting/local"
	localprocess "github.com/mcp-platform/manager/internal/hosting/local/process"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	configstore "github.com/mcp-platform/manager/internal/storage/config"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

// localProviderStub records the desired sets it was handed and answers with the
// URLs it was told to publish.
type localProviderStub struct {
	mu       sync.Mutex
	received [][]localprocess.Source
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

func (*stagedLocalProvider) Reconcile(context.Context, []localprocess.Source) ([]localprocess.Source, error) {
	return nil, errors.New("progressive reconciliation was not used")
}

func (*stagedLocalProvider) ReconcileError(string) error { return nil }

func (p *stagedLocalProvider) ReconcileWithProgress(ctx context.Context, sources []localprocess.Source, onReady func(localprocess.Source)) ([]localprocess.Source, error) {
	active := make([]localprocess.Source, 0, len(sources))
	for index, source := range sources {
		source.URL = "http://127.0.0.1:4711" + source.Spec.MCPPath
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

func (p *blockingLocalProvider) Reconcile(ctx context.Context, _ []localprocess.Source) ([]localprocess.Source, error) {
	close(p.entered)
	select {
	case <-p.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return nil, nil
}

func (*blockingLocalProvider) ReconcileError(string) error { return nil }

func (s *localProviderStub) Reconcile(_ context.Context, sources []localprocess.Source) ([]localprocess.Source, error) {
	s.mu.Lock()
	s.received = append(s.received, append([]localprocess.Source(nil), sources...))
	s.mu.Unlock()
	if s.fail != nil {
		return nil, s.fail
	}
	active := make([]localprocess.Source, 0, len(sources))
	for _, source := range sources {
		if !source.Enabled {
			continue
		}
		source.URL = "http://127.0.0.1:4711" + source.Spec.MCPPath
		active = append(active, source)
	}
	return active, nil
}

func (s *localProviderStub) ReconcileError(serviceID string) error { return s.errors[serviceID] }

func (s *localProviderStub) desiredSets() [][]localprocess.Source {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]localprocess.Source(nil), s.received...)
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

func (r *fakeSourceRegistry) Reload(_ context.Context, id string, config contracts.McpServerConfig) (*mcpstate.ServerSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reloads[id] = config
	if r.reloadCount == nil {
		r.reloadCount = map[string]int{}
	}
	r.reloadCount[id]++
	return &mcpstate.ServerSnapshot{ID: id, Config: config}, nil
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
	host      *localhosting.Host
	provider  *localProviderStub
	registry  *fakeSourceRegistry
	config    *configstore.Store
	overrides *localprocess.ConfigStore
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
	configStore := configstore.NewFile(filepath.Join(t.TempDir(), "config.json"))
	if _, err := configStore.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	harness.config = configStore
	overrides := localprocess.NewConfigStore(docstore.NewFile(
		filepath.Join(t.TempDir(), "overrides.json"),
		localprocess.DefaultConfig, localprocess.NormalizeConfig))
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
