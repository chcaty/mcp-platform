// The API fixture runs offline: the Gateway is an httptest server, the build
// and deploy engines are in-process fakes, and state lives under t.TempDir().
package control

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/catalog"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/localmcp"
	"github.com/mcp-platform/manager/internal/localsources"
	"github.com/mcp-platform/manager/internal/mcpchecks"
	"github.com/mcp-platform/manager/internal/pipeline"
	"github.com/mcp-platform/manager/internal/platform"
	"github.com/mcp-platform/manager/internal/runtime"
	"github.com/mcp-platform/manager/internal/servicecatalog"
	"github.com/mcp-platform/manager/internal/sshkeys"
	"github.com/mcp-platform/manager/internal/toolpublication"
)

// --- fixture -------------------------------------------------------------

// apiFixture is one fully composed control API over offline fakes.
type apiFixture struct {
	api           *ControlAPI
	plane         *ControlPlane
	gateway       *fakeGateway
	registry      *Registry
	publications  *toolpublication.Store
	pipelineStore database.StateStore[pipeline.PipelinesDocument]
	dir           string
}

func gitHostingInfo() platform.HostingModeInfo {
	return platform.HostingModeInfo{
		Mode:                  platform.HostingGit,
		DetectedBy:            "explicit",
		RuntimeControlEnabled: true,
		Capabilities: platform.Capabilities{
			Repositories: true, Builds: true, Deployments: true,
			Pipelines: true, RuntimeInfra: true,
		},
	}
}

// newAPIFixture builds the control API over file-backed stores. local wires the
// local-runtime configuration store as well (the local hosting mode); the
// default fixture behaves like Git hosting, where that store is absent.
func newAPIFixture(t *testing.T, local bool) *apiFixture {
	t.Helper()
	dir := t.TempDir()
	gateway := newFakeGateway(t)

	t.Setenv("RUNTIME_PROVIDER", "")
	t.Setenv("GATEWAY_NODES", "gw1="+gateway.URL)
	t.Setenv("GATEWAY_INTERNAL_URL", "")
	t.Setenv("GATEWAY_PUBLIC_BASE_URL", "")
	t.Setenv("MCP_GIT_SSH_SECRET", "")
	t.Setenv("MAX_JSON_BODY_BYTES", "")

	writeDocument(t, filepath.Join(dir, "deployments.json"), runtime.DeploymentsDocument{
		Version: 1, Deployments: map[string]contracts.Deployment{"dep-1": seededDeployment()},
	})
	writeDocument(t, filepath.Join(dir, "builds.json"), build.BuildsDocument{
		Version: 1, Jobs: map[string]contracts.BuildJob{"job-1": seededBuildJob()},
	})
	writeDocument(t, filepath.Join(dir, "pipelines.json"), pipeline.PipelinesDocument{
		Version: 1, Pipelines: map[string]contracts.Pipeline{"pipe-1": seededPipeline()},
	})
	writeDocument(t, filepath.Join(dir, "tool-publications.json"), toolpublication.Document{
		Version: 1, Publications: map[string]contracts.ToolPublication{"pub-1": seededPublication()},
	})
	writeDocument(t, filepath.Join(dir, "catalog.json"), catalog.CatalogDocument{
		Version:      1,
		Repositories: map[string]contracts.RepositorySpec{"repo-1": seededRepositorySpec()},
		Checkouts:    map[string]catalog.CatalogEntry{},
	})
	if local {
		writeDocument(t, filepath.Join(dir, "local-runtime.json"), localmcp.ConfigDocument{
			Version: 1,
			Services: map[string]localmcp.ConfigEntry{
				"local-1": {
					EnvOverrides: contracts.DeploymentEnvOverrides{"FOO": {Kind: "literal", Value: "bar"}},
					UpdatedAt:    "2025-01-01T00:00:00Z",
				},
			},
		})
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	// The Manager authenticates its own inventory traffic with the control
	// credential, so the fixture carries one: without it a probe would present
	// nothing and the fake Gateway could not tell the two apart.
	registry := NewRegistry(RegistryOptions{
		GatewayBaseURL: gateway.URL,
		ControlToken:   "test-control-token",
	})

	publications := toolpublication.New(database.NewFileDocStore(
		filepath.Join(dir, "tool-publications.json"),
		toolpublication.CreateDefault, toolpublication.NormalizeDocument))
	if err := publications.Load(context.Background()); err != nil {
		t.Fatalf("load publications: %v", err)
	}
	serviceCatalog := servicecatalog.New(database.NewFileDocStore(
		filepath.Join(dir, "service-catalog.json"),
		servicecatalog.CreateDefault, servicecatalog.NormalizeDocument))
	if err := serviceCatalog.Load(context.Background()); err != nil {
		t.Fatalf("load service catalog: %v", err)
	}
	builds := build.NewManager(build.ManagerOptions{
		Store: database.NewFileDocStore(
			filepath.Join(dir, "builds.json"),
			build.CreateDefaultBuilds, build.NormalizeBuildsDocument),
		Catalog:      fakeCatalog{},
		LogDirectory: filepath.Join(dir, "build-logs"),
		Executor:     fakeBuildExecutor{},
	})
	deployments := runtime.NewDeploymentManager(runtime.DeploymentManagerOptions{
		Store: database.NewFileDocStore(
			filepath.Join(dir, "deployments.json"),
			runtime.CreateDefaultDeployments, runtime.NormalizeDeploymentsDocument),
		Driver:       fakeDriver{},
		Catalog:      fakeCatalog{},
		LogDirectory: filepath.Join(dir, "deploy-logs"),
	})
	pipelineStore := database.NewFileDocStore(
		filepath.Join(dir, "pipelines.json"),
		pipeline.CreateDefaultPipelines, pipeline.NormalizePipelinesDocument)
	pipelines := pipeline.NewManager(pipeline.Options{
		Store:       pipelineStore,
		Builds:      builds,
		Deployments: pipelineDeployments{manager: deployments},
	})
	catalogService := catalog.New(catalog.Options{
		Root: filepath.Join(dir, "repositories"),
		Store: database.NewFileDocStore(
			filepath.Join(dir, "catalog.json"),
			catalog.NewCatalogDocument, catalog.NormalizeCatalogDocument),
	})

	var localRuntime *localmcp.ConfigStore
	var localSources *localsources.Host
	if local {
		localRuntime = localmcp.NewConfigStore(database.NewFileDocStore(
			filepath.Join(dir, "local-runtime.json"),
			localmcp.DefaultConfig, localmcp.NormalizeConfig))
		if err := localRuntime.Load(context.Background()); err != nil {
			t.Fatalf("load local runtime config: %v", err)
		}
		// The local-runtime-config response is built from a *discovered* source,
		// so a local fixture needs one: an unknown id must be a 404 even when an
		// override row happens to exist.
		sourcesRoot := filepath.Join(dir, "sources")
		if err := os.MkdirAll(filepath.Join(sourcesRoot, "local-1"), 0o755); err != nil {
			t.Fatalf("create the source directory: %v", err)
		}
		if err := os.WriteFile(filepath.Join(sourcesRoot, "local-1", "Dockerfile"), []byte("FROM scratch\n"), 0o600); err != nil {
			t.Fatalf("write the Dockerfile: %v", err)
		}
		manifest := strings.Join([]string{
			"id: local-1",
			"displayName: Local One",
			"runtime:",
			"  port: 8080",
			"  env:",
			"    FROM_RUNTIME: runtime",
			"development:",
			"  startCommand:",
			"    - run",
			"  envFile: .env.local",
			"  inheritEnv:",
			"    - CI",
			"  env:",
			"    FROM_DEVELOPMENT: development",
			"",
		}, "\n")
		if err := os.WriteFile(filepath.Join(sourcesRoot, "local-1", "mcp.yaml"), []byte(manifest), 0o600); err != nil {
			t.Fatalf("write the manifest: %v", err)
		}
		localSources = localsources.New(localsources.Options{
			Directory:  sourcesRoot,
			Supervisor: &localProviderStub{errors: map[string]error{}},
			Registry:   registry,
			Overrides:  localRuntime,
		})
		if _, err := localSources.Reconcile(context.Background()); err != nil {
			t.Fatalf("reconcile local sources: %v", err)
		}
	}

	plane := NewControlPlane(PlaneOptions{
		// NewConfigStore(nil) is deliberately read-only in these tests: every
		// mutation persists through a *pgxpool.Pool, so the write paths that
		// need it are exercised only up to their validation boundary here.
		Config:         database.NewConfigStore(nil),
		Registry:       registry,
		Deployments:    deployments,
		Builds:         builds,
		Pipelines:      pipelines,
		Catalog:        catalogService,
		SSHKeys:        sshkeys.NewSSHKeyStore(sshkeys.SSHKeyStoreOptions{Root: filepath.Join(dir, "ssh-keys")}),
		Publications:   publications,
		ServiceCatalog: serviceCatalog,
		Conformance:    mcpchecks.NewConformanceRunner(),
		LocalRuntime:   localRuntime,
		LocalSources:   localSources,
		Hosting:        gitHostingInfo(),
	})
	api := NewControlAPI(ControlAPIOptions{Plane: plane, Logger: logger, Version: "test-version"})

	fixture := &apiFixture{
		api: api, plane: plane, gateway: gateway,
		registry: registry, publications: publications, pipelineStore: pipelineStore, dir: dir,
	}
	t.Cleanup(func() {
		if err := plane.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})

	ctx := context.Background()
	demoConfig := contracts.McpServerConfig{
		DisplayName: "Demo Server", Transport: "http", URL: "http://demo.internal/mcp",
		Headers: map[string]string{"Authorization": "Bearer super-secret"},
		Enabled: true, Expose: true,
	}
	if snapshot, err := registry.Reload(ctx, "demo", demoConfig); err != nil || snapshot.Status != ServerConnected {
		t.Fatalf("register demo: status=%v err=%v (fake gateway handshake failed)", snapshot, err)
	}
	if _, err := registry.Reload(ctx, "offdemo", contracts.McpServerConfig{
		DisplayName: "Off Demo", Transport: "http", URL: "http://off.internal/mcp", Enabled: false, Expose: true,
	}); err != nil {
		t.Fatalf("register offdemo: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(dir, "build-logs"), 0o755); err != nil {
		t.Fatalf("create build log directory: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "deploy-logs"), 0o755); err != nil {
		t.Fatalf("create deploy log directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "build-logs", "job-1.log"), []byte("line1\nline2\nline3\n"), 0o600); err != nil {
		t.Fatalf("write build log: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "deploy-logs", "dep-1.log"), []byte("op1\nop2\n"), 0o600); err != nil {
		t.Fatalf("write deploy log: %v", err)
	}
	return fixture
}

// --- request helpers -----------------------------------------------------
