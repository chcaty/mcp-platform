package control

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/deploy"
	gatewaypublish "github.com/mcp-platform/manager/internal/gateway/publish"
	localhosting "github.com/mcp-platform/manager/internal/hosting/local"
	mcpregistry "github.com/mcp-platform/manager/internal/mcp/registry"
	"github.com/mcp-platform/manager/internal/runtime"
	"github.com/mcp-platform/manager/internal/servicecatalog"
	sourcecatalog "github.com/mcp-platform/manager/internal/source/catalog"
	configstore "github.com/mcp-platform/manager/internal/storage/config"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

func TestPublishRoutesReportsMissingGatewayAcknowledgement(t *testing.T) {
	gatewayHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"revision":0}`))
	}))
	defer gatewayHTTP.Close()
	plane := New(Options{
		Gateway:  gatewaypublish.NewPublisher(nil),
		Registry: mcpregistry.New(mcpregistry.Options{GatewayBaseURL: gatewayHTTP.URL, ApplyTimeout: time.Millisecond}),
	})
	if err := plane.PublishRoutes(context.Background()); err == nil || !strings.Contains(err.Error(), "did not acknowledge") {
		t.Fatalf("PublishRoutes() error = %v, want missing acknowledgement", err)
	}
}

// publishingDriver records the replica reads a publish triggers.
type publishingDriver struct {
	pods          []contracts.DeploymentPod
	listPodsCalls int
}

func (d *publishingDriver) Kind() string { return "kubernetes" }

func (d *publishingDriver) Deploy(context.Context, runtime.DeployInput) (runtime.DeployResult, error) {
	return runtime.DeployResult{}, nil
}
func (d *publishingDriver) Remove(context.Context, string, runtime.RemoveOptions) error { return nil }
func (d *publishingDriver) Status(context.Context, string) (runtime.Status, error) {
	return runtime.StatusHealthy, nil
}
func (d *publishingDriver) Logs(context.Context, string, runtime.LogsOptions) (runtime.LogsResult, error) {
	return runtime.LogsResult{}, nil
}
func (d *publishingDriver) ListPods(context.Context, string, contracts.McpRuntimeSpec) ([]contracts.DeploymentPod, error) {
	d.listPodsCalls++
	return d.pods, nil
}

// publishingCatalog answers "unknown repository", which is all a publish needs.
type publishingCatalog struct{}

func (publishingCatalog) Sync(context.Context, []string) error { return nil }
func (publishingCatalog) FindMCP(context.Context, string, string) (*contracts.CatalogMcp, error) {
	return nil, nil
}
func (publishingCatalog) CheckoutDirectory(string) string { return "" }
func (publishingCatalog) Get(context.Context, string) (*contracts.CatalogEntryView, error) {
	return nil, nil
}

// TestPublishRoutesRefreshesReplicasBeforeReading pins the publish-path refresh.
//
// Every publish must carry current Pod addresses and draining flags. Without the
// refresh the snapshot keeps naming replicas that are gone and the Gateway keeps
// routing to them — and on Kubernetes the replica set changes without any Manager
// action, so nothing else would notice either.
func TestPublishRoutesRefreshesReplicasBeforeReading(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	driver := &publishingDriver{pods: []contracts.DeploymentPod{
		{PodID: "pod-a", URL: "http://10.0.0.2:8000", Status: contracts.PodStatusReady},
	}}
	store := docstore.NewFile(filepath.Join(t.TempDir(), "deployments.json"),
		deploy.DefaultDocument, deploy.NormalizeDocument)
	deployments := deploy.New(deploy.Options{
		Store:        store,
		Driver:       driver,
		Catalog:      publishingCatalog{},
		LogDirectory: t.TempDir(),
	})
	// Seeded directly: a real deploy would need a catalog entry, and this test is
	// about the publish path's replica read.
	if _, err := store.Load(ctx); err != nil {
		t.Fatalf("load: %v", err)
	}
	if _, err := store.Mutate(ctx, func(document *deploy.Document) error {
		document.Deployments["weather"] = contracts.Deployment{
			ID: "weather", RepoID: "repo", McpID: "weather", State: contracts.DeploymentHealthy,
			Image: "registry.local/weather:v1", InternalURL: "http://10.0.0.2:8000/mcp",
			Runtime:   &contracts.McpRuntimeSpec{Port: 8000, McpPath: "/mcp"},
			UpdatedAt: "2025-01-01T00:00:00Z",
		}
		return nil
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	gateway := gatewaypublish.NewPublisher(nil)
	plane := New(Options{Deployments: deployments, Gateway: gateway})
	if err := plane.publishRoutesWithoutWaiting(ctx); err != nil {
		t.Fatalf("publishRoutesWithoutWaiting: %v", err)
	}
	if driver.listPodsCalls == 0 {
		t.Fatal("publishRoutes must refresh replica topology before listing deployments")
	}
	snapshot := gateway.Current()
	if snapshot == nil {
		t.Fatal("no snapshot was published")
	}
	entry, ok := snapshot.Document.Servers["weather"]
	if !ok {
		t.Fatalf("the deployment is missing from the published snapshot: %+v", snapshot.Document.Servers)
	}
	if len(entry.Pods) != 1 || entry.Pods[0].PodID != "pod-a" {
		t.Fatalf("published pods = %+v, want the freshly read replica", entry.Pods)
	}
}

// TestReconcileCatalogBuildsEveryDesiredSource pins the candidate sources.
//
// The catalog used to be built from the Gateway's live route list alone, which
// hid every service that is configured but not connected, every repository that
// was synced but never built, and reported an operator-disabled server as
// desired-enabled. The route list is an observation, not a source.
func TestReconcileCatalogBuildsEveryDesiredSource(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	config := configstore.NewFile(filepath.Join(t.TempDir(), "config.json"))
	if _, err := config.Load(ctx); err != nil {
		t.Fatalf("load config: %v", err)
	}
	for id, server := range map[string]contracts.McpServerConfig{
		"configured": {DisplayName: "Configured", Transport: "http", URL: "http://configured.test/mcp", Enabled: true},
		"retired":    {DisplayName: "Retired", Transport: "http", URL: "http://retired.test/mcp", Enabled: false},
	} {
		if err := config.SetServer(ctx, id, server); err != nil {
			t.Fatalf("seed config %s: %v", id, err)
		}
	}

	catalogService := sourcecatalog.New(sourcecatalog.Options{
		Root: t.TempDir(),
		Store: docstore.NewFile(filepath.Join(t.TempDir(), "catalog.json"),
			sourcecatalog.DefaultDocument, sourcecatalog.NormalizeDocument),
	})
	if err := catalogService.Load(ctx); err != nil {
		t.Fatalf("load catalog: %v", err)
	}

	serviceCatalog := servicecatalog.New(docstore.NewFile(
		filepath.Join(t.TempDir(), "services.json"),
		servicecatalog.CreateDefault, servicecatalog.NormalizeDocument))
	if err := serviceCatalog.Load(ctx); err != nil {
		t.Fatalf("load service catalog: %v", err)
	}

	plane := New(Options{
		Config:         config,
		Catalog:        catalogService,
		ServiceCatalog: serviceCatalog,
	})
	if err := plane.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}

	entries := map[string]contracts.McpServiceCatalogEntry{}
	for _, entry := range serviceCatalog.List() {
		entries[entry.ID] = entry
	}
	configured, ok := entries["configured"]
	if !ok {
		t.Fatalf("a configured server is missing from the catalog: %+v", entries)
	}
	if len(configured.Origins) == 0 || configured.Origins[0].Type != "external" {
		t.Errorf("configured origins = %+v, want an external origin", configured.Origins)
	}
	if configured.DesiredState != contracts.DesiredEnabled {
		t.Errorf("configured desired = %q, want enabled", configured.DesiredState)
	}
	retired, ok := entries["retired"]
	if !ok {
		t.Fatal("a disabled server must still appear, so an operator can re-enable it")
	}
	if retired.DesiredState != contracts.DesiredDisabled {
		t.Errorf("retired desired = %q, want disabled", retired.DesiredState)
	}
	if retired.ObservedState != contracts.ObservedDisabled {
		t.Errorf("retired observed = %q, want disabled", retired.ObservedState)
	}
}

// TestReconcileCatalogIncludesRepositoryServices pins the third desired source: a
// scanned mcp.yaml is a service in its own right ("cataloged"), before anything
// was built or deployed. Without it a repository that was synced but never built
// is invisible in the Console — and a multi-endpoint manifest must appear as one
// service per endpoint, exactly as the deployment path registers it.
func TestReconcileCatalogIncludesRepositoryServices(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	store := docstore.NewFile(filepath.Join(t.TempDir(), "catalog.json"),
		sourcecatalog.DefaultDocument, sourcecatalog.NormalizeDocument)
	if _, err := store.Load(ctx); err != nil {
		t.Fatalf("load catalog store: %v", err)
	}
	spec := contracts.RepositorySpec{ID: "repo", URL: "https://git.test/repo.git", Ref: "main", Auth: contracts.RepositoryAuthHTTPSToken, Enabled: true}
	if _, err := store.Mutate(ctx, func(document *sourcecatalog.Document) error {
		document.Repositories["repo"] = spec
		document.Checkouts["repo"] = sourcecatalog.Entry{
			Spec: spec,
			Mcps: map[string]contracts.CatalogMcp{
				"weather": {
					RepoID: "repo", ID: "weather", DisplayName: "Weather", Commit: "abc123",
					Endpoints: []contracts.McpEndpoint{
						{ID: "weather-a", DisplayName: "Weather A", Path: "/mcp-a"},
						{ID: "weather-b", DisplayName: "Weather B", Path: "/mcp-b"},
					},
				},
			},
		}
		return nil
	}); err != nil {
		t.Fatalf("seed catalog: %v", err)
	}
	// A repository that was never synced has no checkout and declares nothing.
	if _, err := store.Mutate(ctx, func(document *sourcecatalog.Document) error {
		document.Repositories["empty"] = contracts.RepositorySpec{ID: "empty", URL: "https://git.test/empty.git"}
		return nil
	}); err != nil {
		t.Fatalf("seed empty repository: %v", err)
	}

	catalogService := sourcecatalog.New(sourcecatalog.Options{Root: t.TempDir(), Store: store})
	if err := catalogService.Load(ctx); err != nil {
		t.Fatalf("load catalog: %v", err)
	}
	serviceCatalog := servicecatalog.New(docstore.NewFile(
		filepath.Join(t.TempDir(), "services.json"),
		servicecatalog.CreateDefault, servicecatalog.NormalizeDocument))
	if err := serviceCatalog.Load(ctx); err != nil {
		t.Fatalf("load service catalog: %v", err)
	}

	plane := New(Options{Catalog: catalogService, ServiceCatalog: serviceCatalog})
	if err := plane.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}

	entries := map[string]contracts.McpServiceCatalogEntry{}
	for _, entry := range serviceCatalog.List() {
		entries[entry.ID] = entry
	}
	for _, id := range []string{"weather-a", "weather-b"} {
		entry, ok := entries[id]
		if !ok {
			t.Fatalf("endpoint %s is missing from the catalog: %+v", id, entries)
		}
		if entry.DesiredState != contracts.DesiredCataloged {
			t.Errorf("%s desired = %q, want cataloged", id, entry.DesiredState)
		}
		if len(entry.Origins) == 0 || entry.Origins[0].Type != "repository" || entry.Origins[0].Commit != "abc123" {
			t.Errorf("%s origins = %+v, want the repository origin with its commit", id, entry.Origins)
		}
	}
	if _, ok := entries["empty"]; ok {
		t.Error("a repository that declares no MCP must not create a service")
	}
	// Selection and repository lifecycle changes apply before the next sync;
	// all endpoints of an excluded source must disappear from this projection.
	for _, change := range []func(*contracts.RepositorySpec){
		func(spec *contracts.RepositorySpec) {
			spec.MCPSelection = &contracts.MCPSelection{MCPIDs: []string{"orders"}}
		},
		func(spec *contracts.RepositorySpec) { spec.MCPSelection = nil; spec.Enabled = false },
	} {
		if _, err := store.Mutate(ctx, func(document *sourcecatalog.Document) error {
			spec := document.Repositories["repo"]
			change(&spec)
			document.Repositories["repo"] = spec
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := plane.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
		if got := serviceCatalog.List(); len(got) != 0 {
			t.Fatalf("excluded repository endpoints remained visible: %+v", got)
		}
	}
}

// TestReconcileCatalogIncludesLocalSources pins the local-source candidate: the
// host knows which services it is actually supervising, so a source whose process
// failed to start is reported as an error rather than as an available service.
func TestReconcileCatalogIncludesLocalSources(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	root := t.TempDir()
	writeLocalSource(t, root, "weather", "id: weather\nruntime:\n  port: 8080\ndevelopment:\n  startCommand:\n    - run\n")
	harness := newLocalSourceHarness(t, root)
	harness.host = localhosting.New(localhosting.Options{
		Directory: root, Supervisor: harness.provider, Config: harness.config,
	})
	if _, err := harness.host.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}

	serviceCatalog := servicecatalog.New(docstore.NewFile(
		filepath.Join(t.TempDir(), "services.json"),
		servicecatalog.CreateDefault, servicecatalog.NormalizeDocument))
	if err := serviceCatalog.Load(ctx); err != nil {
		t.Fatalf("load service catalog: %v", err)
	}
	plane := New(Options{ServiceCatalog: serviceCatalog, LocalSources: harness.host})
	if err := plane.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}

	entry, ok := findServiceEntry(serviceCatalog.List(), "weather")
	if !ok {
		t.Fatalf("the local source is missing from the catalog: %+v", serviceCatalog.List())
	}
	if len(entry.Origins) == 0 || entry.Origins[0].Type != "local" {
		t.Errorf("origins = %+v, want a local origin", entry.Origins)
	}
	if entry.ObservedState != contracts.ObservedConnected {
		t.Errorf("observed = %q, want connected while the process is published", entry.ObservedState)
	}

	// A service the supervisor failed to start must be reported as an error.
	harness.provider.errors["weather"] = errors.New("port 4711 is taken")
	if _, err := harness.host.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if err := plane.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	entry, ok = findServiceEntry(serviceCatalog.List(), "weather")
	if !ok {
		t.Fatal("the failing source must still be listed")
	}
	if entry.ObservedState != contracts.ObservedError || !strings.Contains(entry.Error, "port 4711 is taken") {
		t.Errorf("entry = %+v, want the supervisor failure reported", entry)
	}
}

// findServiceEntry returns one catalog entry by id.
func findServiceEntry(entries []contracts.McpServiceCatalogEntry, id string) (contracts.McpServiceCatalogEntry, bool) {
	for _, entry := range entries {
		if entry.ID == id {
			return entry, true
		}
	}
	return contracts.McpServiceCatalogEntry{}, false
}
