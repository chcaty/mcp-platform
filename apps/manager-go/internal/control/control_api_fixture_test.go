// The API fixture runs offline: the Gateway is an httptest server, the build
// and deploy engines are in-process fakes, and state lives under t.TempDir().
package control

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/catalog"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/mcpchecks"
	"github.com/mcp-platform/manager/internal/pipeline"
	"github.com/mcp-platform/manager/internal/platform"
	"github.com/mcp-platform/manager/internal/runtime"
	"github.com/mcp-platform/manager/internal/servicecatalog"
	"github.com/mcp-platform/manager/internal/sshkeys"
	"github.com/mcp-platform/manager/internal/toolpublication"
)

// --- fake Gateway --------------------------------------------------------

// fakeGateway is an httptest stand-in for the Gateway: it answers the health
// endpoints the Settings status panel probes, the control-status document the
// registry polls, and a minimal Streamable-HTTP JSON-RPC MCP surface the
// Manager-side mcpclient speaks.
type fakeGateway struct {
	*httptest.Server

	mu             sync.Mutex
	rpcs           []string
	authorizations []string
}

// authorizationsSeen returns the Authorization header of every RPC the fake
// Gateway received, in order.
func (g *fakeGateway) authorizationsSeen() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.authorizations...)
}

func newFakeGateway(t *testing.T) *fakeGateway {
	t.Helper()
	gateway := &fakeGateway{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/health" || r.URL.Path == "/health/ready"):
			writeJSONBody(w, http.StatusOK, map[string]any{"status": "ok"})
		case r.Method == http.MethodGet && r.URL.Path == "/internal/control-status":
			writeJSONBody(w, http.StatusOK, map[string]any{"revision": 1})
		default:
			gateway.serveRPC(w, r)
		}
	}))
	gateway.Server = server
	t.Cleanup(server.Close)
	return gateway
}

func (g *fakeGateway) calls() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.rpcs...)
}

type rpcEnvelope struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
}

func (g *fakeGateway) serveRPC(w http.ResponseWriter, r *http.Request) {
	var envelope rpcEnvelope
	if err := json.NewDecoder(r.Body).Decode(&envelope); err != nil {
		http.Error(w, "bad rpc", http.StatusBadRequest)
		return
	}
	g.mu.Lock()
	g.rpcs = append(g.rpcs, envelope.Method)
	g.authorizations = append(g.authorizations, r.Header.Get("Authorization"))
	g.mu.Unlock()

	if len(envelope.ID) == 0 || string(envelope.ID) == "null" {
		// JSON-RPC notification (e.g. notifications/initialized): no response body.
		w.WriteHeader(http.StatusAccepted)
		return
	}

	var result any
	switch envelope.Method {
	case "initialize":
		result = map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities": map[string]any{
				"tools":     map[string]any{},
				"resources": map[string]any{},
				"prompts":   map[string]any{},
			},
			"serverInfo": map[string]any{"name": "fake-gateway", "version": "1.0.0"},
		}
	case "tools/list":
		result = map[string]any{"tools": []any{map[string]any{
			"name": "echo", "description": "Echo input",
			"inputSchema": map[string]any{"type": "object"},
		}}}
	case "resources/list":
		result = map[string]any{"resources": []any{map[string]any{
			"uri": "file:///a", "name": "a",
		}}}
	case "prompts/list":
		result = map[string]any{"prompts": []any{map[string]any{"name": "greet"}}}
	case "tools/call":
		result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "ok"}}}
	case "resources/read":
		result = map[string]any{"contents": []any{map[string]any{"uri": "file:///a", "text": "hello"}}}
	case "prompts/get":
		result = map[string]any{"messages": []any{map[string]any{
			"role": "user", "content": map[string]any{"type": "text", "text": "hi"},
		}}}
	default: // ping and anything else
		result = map[string]any{}
	}
	writeJSONBody(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": envelope.ID, "result": result})
}

func writeJSONBody(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// --- subsystem fakes -----------------------------------------------------

// fakeBuildExecutor stands in for the docker/buildx executor.
type fakeBuildExecutor struct{}

func (fakeBuildExecutor) Probe(context.Context) (build.BuildkitStatus, error) {
	return build.BuildkitStatus{Builder: "fake-builder", Status: build.BuildkitOK, Detail: "driver: docker-container · status: running"}, nil
}

func (fakeBuildExecutor) Build(_ context.Context, _ build.ExecutionInput, onLog func(string)) (build.ExecutionResult, error) {
	if onLog != nil {
		onLog("fake build complete")
	}
	return build.ExecutionResult{Digest: "sha256:" + strings.Repeat("0", 64)}, nil
}

// fakeDriver stands in for the docker runtime driver.
type fakeDriver struct{}

func (fakeDriver) Kind() string { return "docker" }

func (fakeDriver) Deploy(context.Context, runtime.DeployInput) (runtime.DeployResult, error) {
	return runtime.DeployResult{ContainerID: "container-1", InternalURL: "http://10.0.0.9:8000"}, nil
}

func (fakeDriver) Remove(context.Context, string, runtime.RemoveOptions) error { return nil }

func (fakeDriver) Status(context.Context, string) (runtime.RuntimeStatus, error) {
	return runtime.StatusHealthy, nil
}

func (fakeDriver) Logs(context.Context, string, runtime.LogsOptions) (runtime.LogsResult, error) {
	return runtime.LogsResult{Lines: []string{"container line one", "container line two"}, Missing: false}, nil
}

func (fakeDriver) ListPods(context.Context, string, contracts.McpRuntimeSpec) ([]contracts.DeploymentPod, error) {
	return nil, nil
}

// pipelineDeployments adapts *runtime.DeploymentManager to the Manager's
// PipelineDeployments port, exactly like the composition root does.
type pipelineDeployments struct{ manager *runtime.DeploymentManager }

func (a pipelineDeployments) Deploy(ctx context.Context, options pipeline.PipelineDeployOptions) (*contracts.Deployment, error) {
	return a.manager.Deploy(ctx, runtime.DeployOptions{
		RepoID:       options.RepoID,
		McpID:        options.McpID,
		Tag:          options.Tag,
		Digest:       options.Digest,
		Manifest:     options.Manifest,
		DeployID:     options.DeployID,
		Resources:    options.Resources,
		EnvOverrides: options.EnvOverrides,
	})
}

func (a pipelineDeployments) Get(ctx context.Context, id string) (*contracts.Deployment, error) {
	return a.manager.Get(ctx, id)
}

// fakeCatalog answers the repository lookups the build and deploy managers
// need. It never touches git.
type fakeCatalog struct{}

func (fakeCatalog) Sync(context.Context, []string) error { return nil }

func (f fakeCatalog) ResolveMcpAtRef(ctx context.Context, repoID, mcpID, _ string) (*contracts.CatalogMcp, error) {
	return f.FindMcp(ctx, repoID, mcpID)
}

func (fakeCatalog) FindMcp(_ context.Context, repoID, mcpID string) (*contracts.CatalogMcp, error) {
	if repoID == "repo-1" && mcpID == "svc-1" {
		return &contracts.CatalogMcp{
			RepoID: repoID, ID: mcpID, DisplayName: "svc-1",
			ImageRepository: "127.0.0.1:5000/mcp/svc-1",
		}, nil
	}
	return nil, nil
}

func (fakeCatalog) CheckoutDirectory(repoID string) string { return filepath.Join("checkouts", repoID) }

func (fakeCatalog) Get(_ context.Context, repoID string) (*contracts.CatalogEntryView, error) {
	if repoID == "repo-1" {
		return &contracts.CatalogEntryView{Spec: seededRepositorySpec()}, nil
	}
	return nil, nil
}

// --- seeded documents ----------------------------------------------------

func seededDeployment() contracts.Deployment {
	return contracts.Deployment{
		ID: "dep-1", RepoID: "repo-1", McpID: "svc-1",
		Image:         "127.0.0.1:5000/mcp/svc-1:20250101-000000",
		Driver:        "docker",
		State:         contracts.DeploymentHealthy,
		InternalURL:   "http://10.0.0.5:8000",
		ContainerID:   "c-dep-1",
		DeployedAt:    "2025-01-01T00:00:00Z",
		UpdatedAt:     "2025-01-01T00:00:00Z",
		PreviousImage: "127.0.0.1:5000/mcp/svc-1:20241231-000000",
	}
}

func seededBuildJob() contracts.BuildJob {
	return contracts.BuildJob{
		ID: "job-1", RepoID: "repo-1", McpID: "svc-1", Ref: "main",
		ImageRepository: "127.0.0.1:5000/mcp/svc-1", Tag: "20250101-000000",
		Phase: contracts.BuildDone, CreatedAt: "2025-01-01T00:00:00Z",
	}
}

func seededPipeline() contracts.Pipeline {
	return contracts.Pipeline{
		ID: "pipe-1", RepoID: "repo-1", McpID: "svc-1",
		Phase: contracts.PipelineDone, CreatedAt: "2025-01-01T00:00:00Z",
	}
}

func seededPublication() contracts.ToolPublication {
	return contracts.ToolPublication{
		ID: "pub-1", DisplayName: "Pub One", Enabled: true,
		Draft: []contracts.ToolPublicationDraftBinding{
			{ExposedName: "echo", SourceServerID: "demo", SourceToolName: "echo"},
		},
		CreatedAt: "2025-01-01T00:00:00Z", UpdatedAt: "2025-01-01T00:00:00Z",
	}
}

func seededRepositorySpec() contracts.RepositorySpec {
	return contracts.RepositorySpec{
		ID: "repo-1", DisplayName: "Repo One",
		URL: "https://example.com/one.git", Auth: contracts.RepositoryAuthHTTPSToken,
		Ref: "main", Enabled: false, // disabled: a Put/Sync must never shell out to git here
	}
}

func writeDocument(t *testing.T, path string, document any) {
	t.Helper()
	data, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("marshal %s: %v", path, err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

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

// unroutableImageNamespace is the namespace the fixture pins by default. The
// registry probe runs against the real network, so inheriting IMAGE_NAMESPACE
// from the developer's shell — or finding a registry on the documented default
// port — would flip the derived registry status between runs. Port 1 is
// reserved and refuses the connection immediately.
const unroutableImageNamespace = "127.0.0.1:1/mcp"

// newAPIFixture builds the control API over file-backed stores. local wires the
// local-runtime configuration store as well (the local hosting mode); the
// default fixture behaves like Git hosting, where that store is absent.
//
// IMAGE_NAMESPACE is pinned to an address nothing listens on; a test that needs
// a reachable registry builds the fixture with newAPIFixtureWithImageNamespace.
func newAPIFixture(t *testing.T, local bool) *apiFixture {
	t.Helper()
	return newAPIFixtureWithImageNamespace(t, local, unroutableImageNamespace)
}

func newAPIFixtureWithImageNamespace(t *testing.T, local bool, imageNamespace string) *apiFixture {
	t.Helper()
	dir := t.TempDir()
	gateway := newFakeGateway(t)

	t.Setenv("RUNTIME_PROVIDER", "")
	t.Setenv("GATEWAY_NODES", "gw1="+gateway.URL)
	t.Setenv("GATEWAY_INTERNAL_URL", "")
	t.Setenv("GATEWAY_PUBLIC_BASE_URL", "")
	t.Setenv("MCP_GIT_SSH_SECRET", "")
	t.Setenv("MAX_JSON_BODY_BYTES", "")
	t.Setenv("IMAGE_NAMESPACE", imageNamespace)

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
		writeDocument(t, filepath.Join(dir, "local-runtime.json"), runtime.LocalRuntimeConfigDocument{
			Version: 1,
			Services: map[string]runtime.LocalRuntimeConfigEntry{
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

	var localRuntime *runtime.LocalRuntimeConfigStore
	var localSources *LocalSourceHost
	if local {
		localRuntime = runtime.NewLocalRuntimeConfigStore(database.NewFileDocStore(
			filepath.Join(dir, "local-runtime.json"),
			runtime.CreateDefaultLocalRuntimeConfig, runtime.NormalizeLocalRuntimeConfig))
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
		localSources = NewLocalSourceHost(LocalSourceHostOptions{
			Directory: sourcesRoot,
			Provider:  &localProviderStub{errors: map[string]error{}},
			Registry:  registry,
			Overrides: localRuntime,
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

func do(t *testing.T, api *ControlAPI, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	request := httptest.NewRequest(method, target, reader)
	recorder := httptest.NewRecorder()
	api.Handler().ServeHTTP(recorder, request)
	return recorder
}

func decodeAny(t *testing.T, recorder *httptest.ResponseRecorder) any {
	t.Helper()
	var value any
	if err := json.Unmarshal(recorder.Body.Bytes(), &value); err != nil {
		t.Fatalf("decode body %q: %v", recorder.Body.String(), err)
	}
	return value
}

func decodeObject(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	object, ok := decodeAny(t, recorder).(map[string]any)
	if !ok {
		t.Fatalf("body %q is not a JSON object", recorder.Body.String())
	}
	return object
}

func decodeArray(t *testing.T, recorder *httptest.ResponseRecorder) []any {
	t.Helper()
	list, ok := decodeAny(t, recorder).([]any)
	if !ok {
		t.Fatalf("body %q is not a JSON array", recorder.Body.String())
	}
	return list
}

func requireKeys(t *testing.T, object map[string]any, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if _, present := object[key]; !present {
			t.Fatalf("object %#v is missing key %q", object, key)
		}
	}
}

// requireError asserts the exact `{"error": message}` envelope every failing
// endpoint answers with, plus the JSON content type.
func requireError(t *testing.T, recorder *httptest.ResponseRecorder, status int, message string) {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("status = %d, want %d (body %q)", recorder.Code, status, recorder.Body.String())
	}
	if contentType := recorder.Header().Get("Content-Type"); contentType != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want application/json; charset=utf-8", contentType)
	}
	object := decodeObject(t, recorder)
	if len(object) != 1 || object["error"] != message {
		t.Fatalf("error body = %#v, want {error:%q}", object, message)
	}
}

func useFileConfig(t *testing.T, fixture *apiFixture, path string) {
	t.Helper()
	config := database.NewFileConfigStore(path)
	if _, err := config.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	fixture.plane.options.Config = config
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(encoded)
}

// TestServerOriginLocalModeIsNotGated pins the route order: in the TypeScript the
// local-runtime origin answer comes from the service-inventory routes, which run
// before the capability gate, so a local deployment gets its 200/404 rather than
// the runtimeInfrastructure 409. The Go handler checked the gate first, which
// made GET /api/servers/:id/origin fail in exactly the hosting mode that owns the
// answer.
