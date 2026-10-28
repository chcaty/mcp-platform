package deploy

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/runtime"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

// dmFakeCatalog is an in-memory CatalogLookup for the deployment manager tests.
type dmFakeCatalog struct {
	mcps          map[string]*contracts.CatalogMcp
	checkouts     map[string]string
	synced        []string
	syncErr       error
	checkoutError string
}

func newDMFakeCatalog(mcps ...*contracts.CatalogMcp) *dmFakeCatalog {
	catalog := &dmFakeCatalog{
		mcps:      make(map[string]*contracts.CatalogMcp, len(mcps)),
		checkouts: map[string]string{},
	}
	for _, mcp := range mcps {
		catalog.mcps[mcp.RepoID+"\x00"+mcp.ID] = mcp
		catalog.checkouts[mcp.RepoID] = filepath.Join("/checkouts", mcp.RepoID)
	}
	return catalog
}

// Sync records the repositories a deploy asked to refresh.
func (c *dmFakeCatalog) Sync(_ context.Context, ids []string) error {
	if c.syncErr != nil {
		return c.syncErr
	}
	c.synced = append(c.synced, ids...)
	return nil
}

func (c *dmFakeCatalog) FindMCP(_ context.Context, repoID, mcpID string) (*contracts.CatalogMcp, error) {
	entry, ok := c.mcps[repoID+"\x00"+mcpID]
	if !ok {
		return nil, nil
	}
	copied := *entry
	return &copied, nil
}

func (c *dmFakeCatalog) CheckoutDirectory(repoID string) string { return c.checkouts[repoID] }

func (c *dmFakeCatalog) Get(_ context.Context, repoID string) (*contracts.CatalogEntryView, error) {
	directory, ok := c.checkouts[repoID]
	if !ok {
		return nil, nil
	}
	return &contracts.CatalogEntryView{
		Spec:     contracts.RepositorySpec{ID: repoID},
		Checkout: &contracts.RepositoryCheckout{Directory: directory, Error: c.checkoutError},
	}, nil
}

// dmFakeDriver is a scriptable Driver for the deployment manager tests.
type dmFakeDriver struct {
	kind         string
	deployResult runtime.DeployResult
	deployErr    error
	removeErr    error
	status       runtime.Status
	statusErr    error
	pods         []contracts.DeploymentPod
	podsErr      error
	logs         runtime.LogsResult
	logsErr      error

	// mu guards the counters below: RestoreDesiredState restores deployments
	// concurrently, so a driver stub that is only read afterwards must still be
	// safe to call from several goroutines.
	mu           sync.Mutex
	deployCalls  int
	removeCalls  int
	deployInputs []runtime.DeployInput
	removeInputs []runtime.RemoveOptions
}

// removeOptions returns a copy of the remove options the driver was given, so a
// test can assert what a teardown asked for.
func (d *dmFakeDriver) removeOptions() []runtime.RemoveOptions {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]runtime.RemoveOptions(nil), d.removeInputs...)
}

// calls reports how many deploys and removes the driver saw.
func (d *dmFakeDriver) calls() (deploys, removes int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.deployCalls, d.removeCalls
}

// inputs returns a copy of the recorded deploy inputs.
func (d *dmFakeDriver) inputs() []runtime.DeployInput {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]runtime.DeployInput(nil), d.deployInputs...)
}

func (d *dmFakeDriver) Kind() string {
	if d.kind == "" {
		return "docker"
	}
	return d.kind
}

func (d *dmFakeDriver) Deploy(_ context.Context, input runtime.DeployInput) (runtime.DeployResult, error) {
	d.mu.Lock()
	d.deployCalls++
	d.deployInputs = append(d.deployInputs, input)
	d.mu.Unlock()
	if d.deployErr != nil {
		return runtime.DeployResult{}, d.deployErr
	}
	return d.deployResult, nil
}

func (d *dmFakeDriver) Remove(_ context.Context, _ string, options runtime.RemoveOptions) error {
	d.mu.Lock()
	d.removeCalls++
	d.removeInputs = append(d.removeInputs, options)
	d.mu.Unlock()
	return d.removeErr
}

func (d *dmFakeDriver) Status(_ context.Context, _ string) (runtime.Status, error) {
	if d.statusErr != nil {
		return "", d.statusErr
	}
	if d.status == "" {
		return runtime.StatusHealthy, nil
	}
	return d.status, nil
}

func (d *dmFakeDriver) Logs(_ context.Context, _ string, _ runtime.LogsOptions) (runtime.LogsResult, error) {
	if d.logsErr != nil {
		return runtime.LogsResult{}, d.logsErr
	}
	return d.logs, nil
}

func (d *dmFakeDriver) ListPods(_ context.Context, _ string, _ contracts.McpRuntimeSpec) ([]contracts.DeploymentPod, error) {
	if d.podsErr != nil {
		return nil, d.podsErr
	}
	return d.pods, nil
}

// newDMTestManager builds a manager over a file-backed store in a temp dir, so
// the tests never touch the real platform data directory.
func newDMTestManager(t *testing.T, catalog CatalogLookup, driver runtime.Driver, configure ...func(*Options)) *Manager {
	t.Helper()
	options := Options{
		Store: docstore.NewFile[Document](
			filepath.Join(t.TempDir(), "deployments.json"),
			DefaultDocument,
			NormalizeDocument,
		),
		Driver:       driver,
		Catalog:      catalog,
		LogDirectory: filepath.Join(t.TempDir(), "deploy-logs"),
	}
	for _, apply := range configure {
		apply(&options)
	}
	return New(options)
}

func dmSingleEndpointCatalog() *dmFakeCatalog {
	return newDMFakeCatalog(&contracts.CatalogMcp{
		RepoID:          "repo",
		ID:              "weather",
		DisplayName:     "Weather",
		ImageRepository: "registry.local/weather",
		Runtime:         contracts.McpRuntimeSpec{Port: 8000, McpPath: "/mcp"},
	})
}

func dmMultiEndpointCatalog() *dmFakeCatalog {
	return newDMFakeCatalog(&contracts.CatalogMcp{
		RepoID:          "repo",
		ID:              "weather",
		DisplayName:     "Weather",
		ImageRepository: "registry.local/weather",
		Runtime:         contracts.McpRuntimeSpec{Port: 8000},
		Endpoints: []contracts.McpEndpoint{
			{ID: "weather-mcp1", DisplayName: "Weather 1", Path: "/mcp1"},
			{ID: "weather-mcp2", DisplayName: "Weather 2", Path: "/mcp2"},
		},
	})
}
