package control

// Tests for the Manager's HTTP control API (ControlAPI) and the request
// helpers in control_api_http.go.
//
// Everything here runs offline: the Gateway is replaced by an httptest fake
// that speaks enough JSON-RPC MCP for the Manager-side registry, the build and
// deploy engines are replaced by in-process fakes, and every state document is
// a JSON file under t.TempDir() (database.NewFileDocStore). No PostgreSQL, no
// docker, no network.
//
// The status codes and error strings asserted below are the ones the
// TypeScript Manager emits (the removed apps/manager/src/server.ts, control/control-api.ts,
// http/*.ts, http-utils.ts), so the Console can keep talking to either server.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/accounts"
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

func TestDeploymentActionReportsStorageFailure(t *testing.T) {
	for _, action := range []string{"rollback", "retry"} {
		t.Run(action, func(t *testing.T) {
			fixture := newAPIFixture(t, false)
			path := filepath.Join(fixture.dir, "deployments.json")
			if err := os.WriteFile(path, []byte("invalid json"), 0o600); err != nil {
				t.Fatal(err)
			}
			response := do(t, fixture.api, http.MethodPost, "/api/deployments/dep-1/"+action, "")
			if response.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500; body = %q", response.Code, response.Body.String())
			}
		})
	}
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

func TestStandaloneAccountsAuthenticateAndScopeTheControlAPI(t *testing.T) {
	fixture := newAPIFixture(t, false)
	accountService := accounts.New(accounts.NewFileRepository(filepath.Join(t.TempDir(), "accounts.json")))
	if err := accountService.Load(context.Background()); err != nil {
		t.Fatalf("load accounts: %v", err)
	}
	api := NewControlAPI(ControlAPIOptions{Plane: fixture.plane, Accounts: accountService})
	request := func(method, target, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		var reader io.Reader
		if body != "" {
			reader = strings.NewReader(body)
		}
		r := httptest.NewRequest(method, target, reader)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		api.Handler().ServeHTTP(w, r)
		return w
	}

	status := request(http.MethodGet, "/api/auth/status", "", nil)
	if status.Code != http.StatusOK || decodeObject(t, status)["initialized"] != false {
		t.Fatalf("initial auth status = %d %s", status.Code, status.Body.String())
	}
	requireError(t, request(http.MethodGet, "/api/servers", "", nil), http.StatusUnauthorized, "Authentication required")

	setup := request(http.MethodPost, "/api/auth/setup", `{"username":"platform-admin","displayName":"管理员","password":"password-1"}`, nil)
	if setup.Code != http.StatusCreated {
		t.Fatalf("setup = %d %s", setup.Code, setup.Body.String())
	}
	cookies := setup.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != apiSessionCookie || !cookies[0].HttpOnly {
		t.Fatalf("setup cookies = %+v", cookies)
	}
	adminCookie := cookies[0]

	created := request(http.MethodPost, "/api/accounts", `{"username":"project-one","password":"password-2","role":"project","mcpIds":["demo"]}`, adminCookie)
	if created.Code != http.StatusCreated {
		t.Fatalf("create project account = %d %s", created.Code, created.Body.String())
	}
	login := request(http.MethodPost, "/api/auth/login", `{"username":"project-one","password":"password-2"}`, nil)
	if login.Code != http.StatusOK {
		t.Fatalf("project login = %d %s", login.Code, login.Body.String())
	}
	projectCookie := login.Result().Cookies()[0]

	requireError(t, request(http.MethodGet, "/api/accounts", "", projectCookie), http.StatusForbidden, "Administrator permission required")
	requireError(t, request(http.MethodGet, "/api/settings/infra-status", "", projectCookie), http.StatusForbidden, "Administrator permission required")
	requireError(t, request(http.MethodGet, "/api/repositories/repo-1/ssh-key", "", projectCookie), http.StatusForbidden, "Administrator permission required")
	for _, test := range []struct {
		name, method, path string
		status             int
		message            string
	}{
		{"repository write", http.MethodPut, "/api/repositories/repo-1", http.StatusForbidden, "Administrator permission required"},
		{"repository sync", http.MethodPost, "/api/repositories/repo-1/sync", http.StatusForbidden, "Administrator permission required"},
		{"publication", http.MethodGet, "/api/tool-publications", http.StatusForbidden, "Administrator permission required"},
		{"playground scope", http.MethodPost, "/api/playground/offdemo/tools/demo/call", http.StatusNotFound, "Unknown MCP server"},
	} {
		t.Run(test.name, func(t *testing.T) {
			requireError(t, request(test.method, test.path, "", projectCookie), test.status, test.message)
		})
	}
	requireError(t, request(http.MethodGet, "/api/repositories/repo-1/sync", "", projectCookie), http.StatusMethodNotAllowed, "Method not allowed")
	requireError(t, request(http.MethodGet, "/api/unknown", "", projectCookie), http.StatusNotFound, "Not found")
	requireError(t, request(http.MethodGet, "/api/unknown", "", nil), http.StatusUnauthorized, "Authentication required")
	requireError(t, request(http.MethodPost, "/api/deployments", `{"repoId":"repo-1","mcpId":"demo","tag":"latest","id":"dep-1"}`, projectCookie), http.StatusForbidden, "This account is not assigned to MCP svc-1")
	requireError(t, request(http.MethodPost, "/api/pipelines", `{"repoId":"repo-1","mcpId":"demo","id":"dep-1"}`, projectCookie), http.StatusForbidden, "This account is not assigned to MCP svc-1")
	servers := decodeArray(t, request(http.MethodGet, "/api/servers", "", projectCookie))
	if len(servers) != 1 || servers[0].(map[string]any)["id"] != "demo" {
		t.Fatalf("scoped servers = %#v, want demo only", servers)
	}
	requireError(t, request(http.MethodGet, "/api/servers/offdemo/check", "", projectCookie), http.StatusNotFound, "Unknown MCP server")
	me := decodeObject(t, request(http.MethodGet, "/api/me", "", projectCookie))
	if me["role"] != "project" || me["canManage"] != false || me["id"] == "" {
		t.Fatalf("project /me = %#v", me)
	}
	if _, leaked := me["issuer"]; leaked {
		t.Fatalf("management /me leaked MCP UserContext fields: %#v", me)
	}
}

// --- routing table -------------------------------------------------------

type routeCase struct {
	name string
	// method/path/body exercise the supported method.
	method string
	path   string
	body   string
	// status is the expected HTTP status of the supported method.
	status int
	// errText, when set, is the exact {"error"} body expected.
	errText string
	// wantArray asserts the body is a JSON array; wantKey asserts one key.
	wantArray bool
	wantKey   string
	// local builds the local-hosting fixture instead of the Git one.
	local bool
	// allow is the Allow header a wrong method (PATCH) must advertise; empty
	// skips the wrong-method probe.
	allow string
}

func TestControlAPIRoutingTable(t *testing.T) {
	const (
		stdioBody = `{"displayName":"Stdio Demo","enabled":true,"expose":false,"transport":"stdio","command":"node","args":["server.js"]}`
	)
	routes := []routeCase{
		// Session and settings.
		{name: "me", method: http.MethodGet, path: "/api/me", status: 200, wantKey: "canManage", allow: "GET"},
		{name: "settings-mode", method: http.MethodGet, path: "/api/settings/mode", status: 200, wantKey: "capabilities", allow: "GET"},
		{name: "settings-infra-status", method: http.MethodGet, path: "/api/settings/infra-status", status: 200, wantKey: "buildkit", allow: "GET"},
		{name: "settings-ssh-public-key", method: http.MethodGet, path: "/api/settings/ssh-public-key", status: 200, wantKey: "publicKey", allow: "GET, POST"},
		{name: "settings-ssh-public-key-post", method: http.MethodPost, path: "/api/settings/ssh-public-key", body: `{}`, status: 200, wantKey: "publicKey", allow: "GET, POST"},
		{name: "access-grants-get", method: http.MethodGet, path: "/api/access-grants", status: 200, wantArray: true, allow: "GET, PUT"},
		{name: "access-grants-put-invalid", method: http.MethodPut, path: "/api/access-grants", body: `{"bad":1}`, status: 400, errText: "Invalid access grants", allow: "GET, PUT"},
		{name: "audit", method: http.MethodGet, path: "/api/audit", status: 503, errText: "Audit store is not configured", allow: "GET"},
		{name: "external-servers", method: http.MethodGet, path: "/api/external-servers", status: 200, wantArray: true, allow: "GET"},
		{name: "service-catalog", method: http.MethodGet, path: "/api/service-catalog", status: 200, wantArray: true, allow: "GET"},

		// Servers.
		{name: "servers-list", method: http.MethodGet, path: "/api/servers", status: 200, wantArray: true, allow: "GET"},
		{name: "server-put-stdio-rejected", method: http.MethodPut, path: "/api/servers/stdio-demo", body: stdioBody, status: 400, errText: platform.StdioNotSupported, allow: "PUT, DELETE"},
		{name: "server-delete", method: http.MethodDelete, path: "/api/servers/demo", status: 200, wantKey: "ok", allow: "PUT, DELETE"},
		{name: "server-authentication-get", method: http.MethodGet, path: "/api/servers/demo/authentication", status: 200, allow: "GET, PUT"},
		{name: "server-authentication-put-unknown", method: http.MethodPut, path: "/api/servers/ghost/authentication", body: `{}`, status: 404, errText: "Unknown MCP server", allow: "GET, PUT"},
		{name: "server-reload", method: http.MethodPost, path: "/api/servers/demo/reload", status: 200, wantKey: "config", allow: "POST"},
		{name: "server-check-get", method: http.MethodGet, path: "/api/servers/demo/check", status: 200, wantKey: "checks", allow: "GET, POST"},
		{name: "server-check-post", method: http.MethodPost, path: "/api/servers/demo/check", status: 200, wantKey: "checks", allow: "GET, POST"},
		{name: "server-conformance-get", method: http.MethodGet, path: "/api/servers/demo/conformance", status: 200, allow: "GET, POST"},
		{name: "server-conformance-post-unavailable", method: http.MethodPost, path: "/api/servers/offdemo/conformance", status: 200, wantKey: "checks", allow: "GET, POST"},
		{name: "server-origin", method: http.MethodGet, path: "/api/servers/dep-1/origin", status: 200, wantKey: "origin", allow: "GET"},
		{name: "server-runtime-log", method: http.MethodGet, path: "/api/servers/dep-1/runtime-log", status: 200, wantKey: "lines", allow: "GET"},
		{name: "server-local-runtime-config-get-git-mode", method: http.MethodGet, path: "/api/servers/local-1/local-runtime-config", status: 409, errText: "Local runtime configuration is unavailable in Git hosting mode", allow: "GET, PUT"},
		{name: "server-local-runtime-config-put-git-mode", method: http.MethodPut, path: "/api/servers/local-1/local-runtime-config", body: `{"envOverrides":{"A":"1"}}`, status: 409, errText: "Local runtime configuration is unavailable in Git hosting mode", allow: "GET, PUT"},

		// Repositories.
		{name: "repositories-list", method: http.MethodGet, path: "/api/repositories", status: 200, wantArray: true, allow: "GET"},
		{name: "repositories-create-unsupported", method: http.MethodPost, path: "/api/repositories", body: `{}`, status: 405, errText: "Method not allowed", allow: "GET"},
		{name: "repository-get", method: http.MethodGet, path: "/api/repositories/repo-1", status: 200, wantKey: "spec", allow: "GET, PUT, DELETE"},
		{name: "repository-put", method: http.MethodPut, path: "/api/repositories/repo-2", body: `{"url":"https://example.com/x.git","auth":"https-token","ref":"main","enabled":false}`, status: 200, wantKey: "spec", allow: "GET, PUT, DELETE"},
		{name: "repository-delete", method: http.MethodDelete, path: "/api/repositories/repo-1", status: 200, wantKey: "ok", allow: "GET, PUT, DELETE"},
		{name: "repository-sync-unknown", method: http.MethodPost, path: "/api/repositories/ghost/sync", status: 404, errText: "Unknown repository", allow: "POST"},
		{name: "repository-ssh-key-get-none", method: http.MethodGet, path: "/api/repositories/repo-1/ssh-key", status: 404, errText: "该仓库还没有专属 SSH 密钥", allow: "GET, POST"},
		{name: "repository-ssh-key-post", method: http.MethodPost, path: "/api/repositories/repo-1/ssh-key", body: `{}`, status: 200, wantKey: "publicKey", allow: "GET, POST"},

		// Builds.
		{name: "builds-list", method: http.MethodGet, path: "/api/builds", status: 200, wantArray: true, allow: "GET, POST"},
		{name: "builds-create-invalid", method: http.MethodPost, path: "/api/builds", body: `{}`, status: 400, errText: "repoId and mcpId are required", allow: "GET, POST"},
		{name: "build-get-unknown", method: http.MethodGet, path: "/api/builds/ghost", status: 404, errText: "Unknown build job", allow: "GET"},
		{name: "build-log", method: http.MethodGet, path: "/api/builds/job-1/log", status: 200, wantKey: "lines", allow: "GET"},
		{name: "build-retry-unknown", method: http.MethodPost, path: "/api/builds/ghost/retry", status: 404, errText: "Unknown or non-retryable build job", allow: "POST"},

		// Deployments.
		{name: "deployments-list", method: http.MethodGet, path: "/api/deployments", status: 200, wantArray: true, allow: "GET, POST"},
		{name: "deployments-create-invalid", method: http.MethodPost, path: "/api/deployments", body: `{}`, status: 400, errText: "repoId, mcpId and tag are required", allow: "GET, POST"},
		{name: "deployments-create-bad-resources", method: http.MethodPost, path: "/api/deployments", body: `{"repoId":"repo-1","mcpId":"svc-1","tag":"t","resources":{"memory":"lots"}}`, status: 400, errText: `resources.memory must look like "512m", "2g" or "512mb"`, allow: "GET, POST"},
		{name: "deployments-create-bad-volume-size", method: http.MethodPost, path: "/api/deployments", body: `{"repoId":"repo-1","mcpId":"svc-1","tag":"t","volumeSizes":{"data":"huge"}}`, status: 400, errText: `volumeSizes.data must look like "1Gi", "500Mi" or "2G"`, allow: "GET, POST"},
		{name: "deployments-create-bad-volume-sizes-shape", method: http.MethodPost, path: "/api/deployments", body: `{"repoId":"repo-1","mcpId":"svc-1","tag":"t","volumeSizes":["1Gi"]}`, status: 400, errText: "volumeSizes must be an object", allow: "GET, POST"},
		{name: "deployment-get", method: http.MethodGet, path: "/api/deployments/dep-1", status: 200, wantKey: "state", allow: "GET, DELETE"},
		{name: "deployment-get-unknown", method: http.MethodGet, path: "/api/deployments/ghost", status: 404, errText: "Unknown deployment", allow: "GET, DELETE"},
		{name: "deployment-delete-unknown", method: http.MethodDelete, path: "/api/deployments/ghost", status: 404, errText: "Unknown deployment", allow: "GET, DELETE"},
		{name: "deployment-rollback-unknown", method: http.MethodPost, path: "/api/deployments/ghost/rollback", status: 404, errText: "Unknown deployment", allow: "POST"},
		{name: "deployment-retry-unknown", method: http.MethodPost, path: "/api/deployments/ghost/retry", status: 404, errText: "Unknown deployment", allow: "POST"},
		{name: "deployment-log", method: http.MethodGet, path: "/api/deployments/dep-1/log", status: 200, wantKey: "lines", allow: "GET"},
		{name: "deployment-container-log", method: http.MethodGet, path: "/api/deployments/dep-1/container-log", status: 200, wantKey: "lines", allow: "GET"},

		// Pipelines.
		{name: "pipelines-list", method: http.MethodGet, path: "/api/pipelines", status: 200, wantArray: true, allow: "GET, POST"},
		{name: "pipelines-create-invalid-id", method: http.MethodPost, path: "/api/pipelines", body: `{"repoId":"repo-1","mcpId":"svc-1","id":"bad id!"}`, status: 400, errText: `Invalid deployment id "bad id!"`, allow: "GET, POST"},
		{name: "pipelines-create-bad-volume-name", method: http.MethodPost, path: "/api/pipelines", body: `{"repoId":"repo-1","mcpId":"svc-1","volumeSizes":{"-data":"1Gi"}}`, status: 400, errText: `invalid volume name "-data"`, allow: "GET, POST"},
		{name: "pipeline-get", method: http.MethodGet, path: "/api/pipelines/pipe-1", status: 200, wantKey: "phase", allow: "GET"},
		{name: "pipeline-get-unknown", method: http.MethodGet, path: "/api/pipelines/ghost", status: 404, errText: "Unknown pipeline", allow: "GET"},
		{name: "pipeline-retry-unknown", method: http.MethodPost, path: "/api/pipelines/ghost/retry", status: 404, errText: "Unknown pipeline", allow: "POST"},

		// Tool publications.
		{name: "publications-list", method: http.MethodGet, path: "/api/tool-publications", status: 200, wantArray: true, allow: "GET, POST"},
		{name: "publication-create", method: http.MethodPost, path: "/api/tool-publications", body: `{"id":"route-probe","displayName":"Route Probe"}`, status: 201, wantKey: "enabled", allow: "GET, POST"},
		{name: "publication-get", method: http.MethodGet, path: "/api/tool-publications/pub-1", status: 200, wantKey: "draft", allow: "GET, PUT, DELETE"},
		{name: "publication-put", method: http.MethodPut, path: "/api/tool-publications/pub-1", body: `{"displayName":"Renamed"}`, status: 200, wantKey: "enabled", allow: "GET, PUT, DELETE"},
		{name: "publication-delete", method: http.MethodDelete, path: "/api/tool-publications/pub-1", status: 200, wantKey: "ok", allow: "GET, PUT, DELETE"},
		{name: "publication-validate", method: http.MethodPost, path: "/api/tool-publications/pub-1/validate", status: 200, wantKey: "valid", allow: "POST"},
		{name: "publication-publish", method: http.MethodPost, path: "/api/tool-publications/pub-1/publish", status: 200, wantKey: "activeRevision", allow: "POST"},

		// Playground proxy and the platform tool.
		{name: "playground-tool-call", method: http.MethodPost, path: "/api/playground/demo/tools/echo/call", body: `{"arguments":{"x":1}}`, status: 200, allow: "POST"},
		{name: "playground-resource-read", method: http.MethodPost, path: "/api/playground/demo/resources/read", body: `{"uri":"file:///a"}`, status: 200, allow: "POST"},
		{name: "playground-prompt-get", method: http.MethodPost, path: "/api/playground/demo/prompts/greet/get", body: `{}`, status: 200, allow: "POST"},
		{name: "platform-current-user-call", method: http.MethodPost, path: "/api/platform/tools/platform_get_current_user/call", body: `{}`, status: 200, allow: "POST"},
	}

	for _, testCase := range routes {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newAPIFixture(t, testCase.local)

			recorder := do(t, fixture.api, testCase.method, testCase.path, testCase.body)
			if recorder.Code != testCase.status {
				t.Fatalf("%s %s: status = %d, want %d (body %q)",
					testCase.method, testCase.path, recorder.Code, testCase.status, recorder.Body.String())
			}
			if contentType := recorder.Header().Get("Content-Type"); contentType != "application/json; charset=utf-8" {
				t.Fatalf("Content-Type = %q, want application/json; charset=utf-8", contentType)
			}
			if testCase.errText != "" {
				object := decodeObject(t, recorder)
				if object["error"] != testCase.errText {
					t.Fatalf("error = %#v, want %q", object["error"], testCase.errText)
				}
			}
			if testCase.wantArray {
				decodeArray(t, recorder)
			}
			if testCase.wantKey != "" {
				requireKeys(t, decodeObject(t, recorder), testCase.wantKey)
			}

			if testCase.allow == "" {
				return
			}
			// A known path with an unsupported method answers the JSON 405 with
			// an Allow header, never the ServeMux plain-text default.
			wrong := do(t, fixture.api, http.MethodPatch, testCase.path, "")
			if wrong.Code != http.StatusMethodNotAllowed {
				t.Fatalf("PATCH %s: status = %d, want 405 (body %q)",
					testCase.path, wrong.Code, wrong.Body.String())
			}
			if allow := wrong.Header().Get("Allow"); allow != testCase.allow {
				t.Fatalf("PATCH %s: Allow = %q, want %q", testCase.path, allow, testCase.allow)
			}
			requireError(t, wrong, http.StatusMethodNotAllowed, "Method not allowed")
		})
	}
}

func TestRoutingHealthAndUnknownPaths(t *testing.T) {
	fixture := newAPIFixture(t, false)

	health := do(t, fixture.api, http.MethodGet, "/health", "")
	if health.Code != http.StatusOK {
		t.Fatalf("GET /health: status = %d, want 200", health.Code)
	}
	body := decodeObject(t, health)
	if body["status"] != "ok" || body["version"] != "test-version" {
		t.Fatalf("health body = %#v, want status ok and the configured version", body)
	}
	// /health answers every method, exactly like the TypeScript server.
	if post := do(t, fixture.api, http.MethodPost, "/health", ""); post.Code != http.StatusOK {
		t.Fatalf("POST /health: status = %d, want 200", post.Code)
	}

	for _, target := range []string{
		"/api/unknown",
		"/api",
		"/api/",
		"/api/servers/one/two/three",
		"/api/servers/",
		"/api/tool-publications/pub-1/unknown-action",
		"/api/settings/unknown",
	} {
		recorder := do(t, fixture.api, http.MethodGet, target, "")
		requireError(t, recorder, http.StatusNotFound, "Not found")
	}
}

// --- `enabled` defaulting (input.enabled ?? true / ?? current.enabled) -----

func TestPublicationEnabledDefaulting(t *testing.T) {
	fixture := newAPIFixture(t, false)

	// Create without `enabled` must default to true before Publications.Create.
	created := do(t, fixture.api, http.MethodPost, "/api/tool-publications",
		`{"id":"pub-a","displayName":"A"}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create without enabled: status = %d, want 201 (body %q)", created.Code, created.Body.String())
	}
	body := decodeObject(t, created)
	if _, present := body["enabled"]; !present {
		t.Fatalf("create response %#v must carry the enabled key", body)
	}
	if body["enabled"] != true {
		t.Fatalf("create without enabled: enabled = %#v, want true", body["enabled"])
	}
	if publication := fixture.publications.Get("pub-a"); publication == nil || !publication.Enabled {
		t.Fatalf("stored publication = %#v, want Enabled true", publication)
	}

	// Create with an explicit `false` must stay disabled.
	createdDisabled := do(t, fixture.api, http.MethodPost, "/api/tool-publications",
		`{"id":"pub-b","displayName":"B","enabled":false}`)
	if createdDisabled.Code != http.StatusCreated {
		t.Fatalf("create with enabled false: status = %d, want 201", createdDisabled.Code)
	}
	if got := decodeObject(t, createdDisabled)["enabled"]; got != false {
		t.Fatalf("create with enabled false: enabled = %#v, want false", got)
	}
	if publication := fixture.publications.Get("pub-b"); publication == nil || publication.Enabled {
		t.Fatalf("stored publication = %#v, want Enabled false", publication)
	}

	// Update without `enabled` must keep the stored value (input.enabled ?? current.enabled).
	updatedKept := do(t, fixture.api, http.MethodPut, "/api/tool-publications/pub-b",
		`{"displayName":"B renamed"}`)
	if updatedKept.Code != http.StatusOK {
		t.Fatalf("update without enabled: status = %d, want 200", updatedKept.Code)
	}
	if got := decodeObject(t, updatedKept)["enabled"]; got != false {
		t.Fatalf("update without enabled: enabled = %#v, want the stored false", got)
	}

	// Update with an explicit value must apply it.
	updatedDisabled := do(t, fixture.api, http.MethodPut, "/api/tool-publications/pub-a",
		`{"displayName":"A renamed","enabled":false}`)
	if updatedDisabled.Code != http.StatusOK {
		t.Fatalf("update with enabled false: status = %d, want 200", updatedDisabled.Code)
	}
	if got := decodeObject(t, updatedDisabled)["enabled"]; got != false {
		t.Fatalf("update with enabled false: enabled = %#v, want false", got)
	}
	if publication := fixture.publications.Get("pub-a"); publication == nil || publication.Enabled {
		t.Fatalf("stored publication = %#v, want Enabled false after explicit update", publication)
	}

	updatedEnabled := do(t, fixture.api, http.MethodPut, "/api/tool-publications/pub-a",
		`{"displayName":"A again","enabled":true}`)
	if got := decodeObject(t, updatedEnabled)["enabled"]; got != true {
		t.Fatalf("update with enabled true: enabled = %#v, want true", got)
	}
}

// --- request/response JSON shapes ----------------------------------------

func TestResponseJSONShapes(t *testing.T) {
	fixture := newAPIFixture(t, false)

	t.Run("servers-list", func(t *testing.T) {
		list := decodeArray(t, do(t, fixture.api, http.MethodGet, "/api/servers", ""))
		var demo map[string]any
		for _, item := range list {
			object := item.(map[string]any)
			if object["id"] == "demo" {
				demo = object
			}
		}
		if demo == nil {
			t.Fatalf("servers list %#v has no demo entry", list)
		}
		requireKeys(t, demo, "id", "config", "status", "tools", "resources", "prompts", "catalog")
		config := demo["config"].(map[string]any)
		requireKeys(t, config, "displayName", "transport", "url", "enabled", "expose", "headers")
		// SafeSnapshot redacts credentials before a snapshot leaves the API.
		if headers := config["headers"].(map[string]any); headers["Authorization"] != "***" {
			t.Fatalf("headers = %#v, want every value redacted to ***", headers)
		}
		tools := demo["tools"].([]any)
		if len(tools) != 1 || tools[0].(map[string]any)["name"] != "echo" {
			t.Fatalf("tools = %#v, want the single downstream echo tool", tools)
		}
		catalogView := demo["catalog"].(map[string]any)
		requireKeys(t, catalogView, "uid", "originTypes", "desiredState", "observedState", "conflicts", "lastSeenAt")
		if _, ok := catalogView["conflicts"].([]any); !ok {
			t.Fatalf("conflicts = %#v, want a JSON array (never null)", catalogView["conflicts"])
		}
	})

	t.Run("deployments-list", func(t *testing.T) {
		list := decodeAny(t, do(t, fixture.api, http.MethodGet, "/api/deployments", ""))
		expected, err := json.Marshal([]contracts.Deployment{seededDeployment()})
		if err != nil {
			t.Fatalf("marshal expected: %v", err)
		}
		var want any
		if err := json.Unmarshal(expected, &want); err != nil {
			t.Fatalf("decode expected: %v", err)
		}
		if !reflect.DeepEqual(list, want) {
			t.Fatalf("deployments = %s, want %s", mustJSON(t, list), expected)
		}
	})

	t.Run("builds-list", func(t *testing.T) {
		list := decodeAny(t, do(t, fixture.api, http.MethodGet, "/api/builds", ""))
		expected, err := json.Marshal([]contracts.BuildJob{seededBuildJob()})
		if err != nil {
			t.Fatalf("marshal expected: %v", err)
		}
		var want any
		if err := json.Unmarshal(expected, &want); err != nil {
			t.Fatalf("decode expected: %v", err)
		}
		if !reflect.DeepEqual(list, want) {
			t.Fatalf("builds = %s, want %s", mustJSON(t, list), expected)
		}
	})

	t.Run("tool-publications", func(t *testing.T) {
		list := decodeArray(t, do(t, fixture.api, http.MethodGet, "/api/tool-publications", ""))
		if len(list) != 1 {
			t.Fatalf("publications = %#v, want the seeded publication", list)
		}
		publication := list[0].(map[string]any)
		requireKeys(t, publication, "id", "displayName", "enabled", "draft", "createdAt", "updatedAt")
		if publication["enabled"] != true {
			t.Fatalf("enabled = %#v, want true", publication["enabled"])
		}
		draft := publication["draft"].([]any)
		binding := draft[0].(map[string]any)
		requireKeys(t, binding, "exposedName", "sourceServerId", "sourceToolName")
	})

	t.Run("service-catalog", func(t *testing.T) {
		list := decodeArray(t, do(t, fixture.api, http.MethodGet, "/api/service-catalog", ""))
		if len(list) == 0 {
			t.Fatal("service catalog is empty, want at least the registered demo server")
		}
		entry := list[0].(map[string]any)
		requireKeys(t, entry, "uid", "id", "displayName", "origins", "desiredState",
			"observedState", "conflicts", "firstSeenAt", "lastSeenAt", "updatedAt")
		origins := entry["origins"].([]any)
		origin := origins[0].(map[string]any)
		requireKeys(t, origin, "type")
	})

	t.Run("settings-infra-status", func(t *testing.T) {
		body := decodeObject(t, do(t, fixture.api, http.MethodGet, "/api/settings/infra-status", ""))
		requireKeys(t, body, "gateway", "buildkit")
		nodes := body["gateway"].(map[string]any)["nodes"].([]any)
		if len(nodes) != 1 {
			t.Fatalf("nodes = %#v, want the one GATEWAY_NODES entry", nodes)
		}
		node := nodes[0].(map[string]any)
		requireKeys(t, node, "id", "url", "status", "latencyMs")
		if node["id"] != "gw1" || node["status"] != "ok" {
			t.Fatalf("node = %#v, want id gw1 probed ok", node)
		}
		// The Console reads `status === "ok"` and renders `detail`; an
		// `available` boolean made the runtime strip show a permanent red dot.
		buildkit := body["buildkit"].(map[string]any)
		requireKeys(t, buildkit, "builder", "status", "detail")
		if buildkit["status"] != "ok" {
			t.Fatalf("buildkit = %#v, want status ok", buildkit)
		}
		if buildkit["builder"] != "fake-builder" {
			t.Fatalf("buildkit builder = %#v", buildkit["builder"])
		}
		if buildkit["detail"] == "" {
			t.Fatalf("buildkit detail must be reported: %#v", buildkit)
		}
	})

	t.Run("settings-mode", func(t *testing.T) {
		body := decodeObject(t, do(t, fixture.api, http.MethodGet, "/api/settings/mode", ""))
		requireKeys(t, body, "mode", "detectedBy", "localSourcesEnabled", "runtimeControlEnabled", "capabilities")
		if body["mode"] != "git" {
			t.Fatalf("mode = %#v, want git", body["mode"])
		}
		capabilities := body["capabilities"].(map[string]any)
		requireKeys(t, capabilities, "localSupervisor", "sourceDiscovery", "repositories",
			"builds", "deployments", "pipelines", "runtimeInfrastructure")
		if capabilities["repositories"] != true || capabilities["runtimeInfrastructure"] != true {
			t.Fatalf("capabilities = %#v, want the git capabilities enabled", capabilities)
		}
	})

	t.Run("me", func(t *testing.T) {
		body := decodeObject(t, do(t, fixture.api, http.MethodGet, "/api/me", ""))
		requireKeys(t, body, "id", "username", "role", "mcpIds", "canManage")
		if body["id"] != "platform-console" || body["canManage"] != true {
			t.Fatalf("me = %#v, want the fallback management identity with canManage", body)
		}
		if _, leaked := body["issuer"]; leaked {
			t.Fatalf("management /me leaked MCP UserContext fields: %#v", body)
		}
	})

	t.Run("servers-detail-views", func(t *testing.T) {
		origin := decodeObject(t, do(t, fixture.api, http.MethodGet, "/api/servers/dep-1/origin", ""))
		requireKeys(t, origin, "id", "origin", "owners", "running", "deployment")
		if origin["origin"] != "deployment" {
			t.Fatalf("origin = %#v, want deployment", origin["origin"])
		}
		deployment := origin["deployment"].(map[string]any)
		requireKeys(t, deployment, "id", "state", "image", "repoId", "mcpId", "driver", "shared")

		logView := decodeObject(t, do(t, fixture.api, http.MethodGet, "/api/servers/dep-1/runtime-log", ""))
		requireKeys(t, logView, "available", "origin", "deployment", "lines")
		if logView["available"] != true {
			t.Fatalf("runtime-log = %#v, want available true for a managed deployment", logView)
		}

		check := decodeObject(t, do(t, fixture.api, http.MethodGet, "/api/servers/demo/check", ""))
		requireKeys(t, check, "schemaVersion", "serverId", "status", "checkedAt", "checks")
		if check["serverId"] != "demo" {
			t.Fatalf("check = %#v, want serverId demo", check)
		}

		authentication := do(t, fixture.api, http.MethodGet, "/api/servers/demo/authentication", "")
		if authentication.Code != http.StatusOK || strings.TrimSpace(authentication.Body.String()) != "null" {
			t.Fatalf("authentication = %d %q, want 200 null when nothing is configured", authentication.Code, authentication.Body.String())
		}
	})

	t.Run("repository-and-key-views", func(t *testing.T) {
		repository := decodeObject(t, do(t, fixture.api, http.MethodGet, "/api/repositories/repo-1", ""))
		requireKeys(t, repository, "spec")
		spec := repository["spec"].(map[string]any)
		requireKeys(t, spec, "id", "url", "auth", "ref", "enabled")

		key := decodeObject(t, do(t, fixture.api, http.MethodPost, "/api/repositories/repo-1/ssh-key", `{}`))
		requireKeys(t, key, "repoId", "secretRef", "managed", "publicKey", "created")
		if key["repoId"] != "repo-1" || key["managed"] != true {
			t.Fatalf("ssh key view = %#v, want the managed repo-1 deploy key", key)
		}
		if publicKey, _ := key["publicKey"].(string); !strings.HasPrefix(publicKey, "ssh-ed25519 ") {
			t.Fatalf("publicKey = %#v, want an authorized_keys line", key["publicKey"])
		}
	})

	t.Run("log-views", func(t *testing.T) {
		buildLog := decodeObject(t, do(t, fixture.api, http.MethodGet, "/api/builds/job-1/log", ""))
		lines := buildLog["lines"].([]any)
		if len(lines) != 3 || lines[0] != "line1" {
			t.Fatalf("build log = %#v, want the three seeded lines", buildLog)
		}
		slice := decodeObject(t, do(t, fixture.api, http.MethodGet, "/api/builds/job-1/log?offset=1&lines=1", ""))
		requireKeys(t, slice, "lines", "total")
		if slice["total"] != float64(3) || len(slice["lines"].([]any)) != 1 {
			t.Fatalf("build log slice = %#v, want one line of three", slice)
		}

		deploymentLog := decodeObject(t, do(t, fixture.api, http.MethodGet, "/api/deployments/dep-1/log", ""))
		if len(deploymentLog["lines"].([]any)) != 2 {
			t.Fatalf("deployment log = %#v, want the two seeded lines", deploymentLog)
		}
		containerLog := decodeObject(t, do(t, fixture.api, http.MethodGet, "/api/deployments/dep-1/container-log", ""))
		requireKeys(t, containerLog, "lines", "missing")
		if containerLog["missing"] != false {
			t.Fatalf("container log = %#v, want missing false from the fake driver", containerLog)
		}
	})
}

// --- error paths ---------------------------------------------------------

// tsStdioNotSupported pins the exact TypeScript string (STDIO_NOT_SUPPORTED in
// server-validation.ts) so a rewrite cannot drift silently.
const tsStdioNotSupported = "stdio MCP servers are not supported: the Gateway only speaks Streamable HTTP. Declare the service in a repository mcp.yaml (or the local mcp-services directory) so the execution plane publishes an HTTP endpoint for it."

func TestErrorPaths(t *testing.T) {
	fixture := newAPIFixture(t, false)

	t.Run("invalid-json-body", func(t *testing.T) {
		requireError(t, do(t, fixture.api, http.MethodPost, "/api/tool-publications", "{not json"),
			http.StatusBadRequest, "Request body must be valid JSON")
		requireError(t, do(t, fixture.api, http.MethodPut, "/api/servers/demo", "[1,2"),
			http.StatusBadRequest, "Request body must be valid JSON")
	})

	t.Run("oversized-body", func(t *testing.T) {
		t.Setenv("MAX_JSON_BODY_BYTES", "64")
		body := `{"id":"x","displayName":"` + strings.Repeat("d", 200) + `"}`
		requireError(t, do(t, fixture.api, http.MethodPost, "/api/tool-publications", body),
			http.StatusRequestEntityTooLarge, "JSON request body exceeds 64 bytes")
	})

	t.Run("stdio-transport-rejected-like-ts", func(t *testing.T) {
		body := `{"displayName":"Stdio Demo","enabled":true,"expose":false,"transport":"stdio","command":"node"}`
		requireError(t, do(t, fixture.api, http.MethodPut, "/api/servers/stdio-demo", body),
			http.StatusBadRequest, tsStdioNotSupported)
		if platform.StdioNotSupported != tsStdioNotSupported {
			t.Fatalf("platform.StdioNotSupported drifted from the TS literal")
		}
	})

	t.Run("invalid-server-config", func(t *testing.T) {
		requireError(t, do(t, fixture.api, http.MethodPut, "/api/servers/demo", `{"transport":"http"}`),
			http.StatusBadRequest, "Invalid MCP server configuration")
		// An omitted `enabled` is a rejection, not a silent false.
		requireError(t, do(t, fixture.api, http.MethodPut, "/api/servers/demo",
			`{"displayName":"X","expose":true,"transport":"http","url":"http://x/mcp"}`),
			http.StatusBadRequest, "Invalid MCP server configuration")
	})

	t.Run("unknown-ids", func(t *testing.T) {
		requireError(t, do(t, fixture.api, http.MethodGet, "/api/tool-publications/ghost", ""),
			http.StatusNotFound, "Unknown tool publication")
		requireError(t, do(t, fixture.api, http.MethodGet, "/api/servers/ghost/check", ""),
			http.StatusNotFound, "Unknown MCP server")
		requireError(t, do(t, fixture.api, http.MethodPost, "/api/servers/ghost/reload", ""),
			http.StatusNotFound, "Unknown MCP server")
		requireError(t, do(t, fixture.api, http.MethodGet, "/api/deployments/ghost", ""),
			http.StatusNotFound, "Unknown deployment")
		requireError(t, do(t, fixture.api, http.MethodGet, "/api/builds/ghost", ""),
			http.StatusNotFound, "Unknown build job")
		requireError(t, do(t, fixture.api, http.MethodGet, "/api/pipelines/ghost", ""),
			http.StatusNotFound, "Unknown pipeline")
		requireError(t, do(t, fixture.api, http.MethodGet, "/api/repositories/ghost", ""),
			http.StatusNotFound, "Unknown repository")
	})

	t.Run("publication-validation", func(t *testing.T) {
		requireError(t, do(t, fixture.api, http.MethodPost, "/api/tool-publications", `{"id":"x"}`),
			http.StatusBadRequest, "Invalid tool publication")
		requireError(t, do(t, fixture.api, http.MethodPost, "/api/tool-publications", `{"id":"x","displayName":7}`),
			http.StatusBadRequest, "Invalid tool publication")
		requireError(t, do(t, fixture.api, http.MethodPut, "/api/tool-publications/pub-1", `{"enabled":"yes"}`),
			http.StatusBadRequest, "Invalid tool publication")
	})

	t.Run("downstream-authentication-validation", func(t *testing.T) {
		requireError(t, do(t, fixture.api, http.MethodPut, "/api/servers/demo/authentication", `{"type":"bearer"}`),
			http.StatusBadRequest, "Invalid downstream authentication configuration")
	})

	t.Run("access-grants-validation", func(t *testing.T) {
		requireError(t, do(t, fixture.api, http.MethodPut, "/api/access-grants",
			`[{"subjectType":"nobody","subjectId":"*","serverId":"*","actions":["call"]}]`),
			http.StatusBadRequest, "Invalid access grants")
	})

	t.Run("playground-validation", func(t *testing.T) {
		requireError(t, do(t, fixture.api, http.MethodPost, "/api/playground/ghost/tools/echo/call", `{}`),
			http.StatusNotFound, "Unknown MCP server")
		requireError(t, do(t, fixture.api, http.MethodPost, "/api/playground/offdemo/resources/read", `{"uri":"file:///a"}`),
			http.StatusNotFound, "MCP server is not connected")
		requireError(t, do(t, fixture.api, http.MethodPost, "/api/playground/demo/resources/read", `{}`),
			http.StatusBadRequest, "uri is required")
	})

	t.Run("ssh-public-key-secret-missing", func(t *testing.T) {
		requireError(t, do(t, fixture.api, http.MethodGet, "/api/settings/ssh-public-key?secretRef=env:MISSING_SECRET", ""),
			http.StatusBadRequest, "Secret is unavailable: env:MISSING_SECRET")
	})

	t.Run("repository-id-validation", func(t *testing.T) {
		requireError(t, do(t, fixture.api, http.MethodGet, "/api/repositories/bad%20id/ssh-key", ""),
			http.StatusBadRequest, "Invalid repository id")
	})

	t.Run("local-runtime-reserved-names", func(t *testing.T) {
		local := newAPIFixture(t, true)
		requireError(t, do(t, local.api, http.MethodPut, "/api/servers/local-1/local-runtime-config",
			`{"envOverrides":{"PORT":{"kind":"literal","value":"1"}}}`),
			http.StatusBadRequest, "PORT is managed by the local supervisor")
		requireError(t, do(t, local.api, http.MethodGet, "/api/servers/ghost/local-runtime-config", ""),
			http.StatusNotFound, "Unknown local MCP service")
	})
}

// --- capability gate and unconfigured subsystems --------------------------

func TestCapabilityGateAndSubsystemErrors(t *testing.T) {
	// A plane with no git-side subsystems falls back to the local capability
	// view; the gated routes must answer the platform's 409 envelope.
	api := NewControlAPI(ControlAPIOptions{
		Plane:  NewControlPlane(PlaneOptions{}),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})

	repositories := do(t, api, http.MethodGet, "/api/repositories", "")
	if repositories.Code != http.StatusConflict {
		t.Fatalf("GET /api/repositories: status = %d, want 409", repositories.Code)
	}
	body := decodeObject(t, repositories)
	if body["error"] != "Capability repositories is unavailable in local hosting mode" ||
		body["code"] != "PLATFORM_CAPABILITY_UNAVAILABLE" ||
		body["mode"] != "local" ||
		body["capability"] != "repositories" {
		t.Fatalf("capability error = %#v, want the TS 409 envelope", body)
	}

	origin := do(t, api, http.MethodGet, "/api/servers/any/origin", "")
	if origin.Code != http.StatusConflict {
		t.Fatalf("GET origin: status = %d, want 409", origin.Code)
	}
	if got := decodeObject(t, origin)["capability"]; got != "runtimeInfrastructure" {
		t.Fatalf("capability = %#v, want runtimeInfrastructure", got)
	}

	// An unknown capability fails closed. The gate used to answer "available" for
	// anything its switch did not name, so a typo skipped the check entirely; the
	// 409 names the value so the mistake is visible.
	unknown := httptest.NewRecorder()
	if answered := api.apiGate(unknown, apiCapability("not-a-capability")); !answered {
		t.Fatal("an unknown capability must be answered, not passed through")
	}
	if unknown.Code != http.StatusConflict {
		t.Fatalf("unknown capability status = %d, want 409", unknown.Code)
	}
	if got := decodeObject(t, unknown)["capability"]; got != "not-a-capability" {
		t.Fatalf("capability = %#v, want the value that was passed", got)
	}

	// Subsystems the composition root did not wire answer 503.
	requireError(t, do(t, api, http.MethodGet, "/api/tool-publications", ""),
		http.StatusServiceUnavailable, "Tool publications are not configured")
	requireError(t, do(t, api, http.MethodGet, "/api/audit", ""),
		http.StatusServiceUnavailable, "Audit store is not configured")
	requireError(t, do(t, api, http.MethodPost, "/api/playground/s/tools/t/call", `{}`),
		http.StatusServiceUnavailable, "Gateway registry is not configured")
	requireError(t, do(t, api, http.MethodPost, "/api/platform/tools/platform_get_current_user/call", `{}`),
		http.StatusServiceUnavailable, "Gateway registry is not configured")

	// The inventory read side is nil-safe and still answers.
	servers := do(t, api, http.MethodGet, "/api/servers", "")
	if servers.Code != http.StatusOK || servers.Body.String() != "[]" {
		t.Fatalf("GET /api/servers = %d %q, want 200 []", servers.Code, servers.Body.String())
	}
}

// --- local runtime configuration -----------------------------------------

func TestLocalRuntimeConfigRoutes(t *testing.T) {
	fixture := newAPIFixture(t, true)

	// The response is built from the discovered source, not from the override
	// row: the Console's local-variable editor needs the manifest, the environment
	// it declares, the env file and the names it inherits. Those members used to
	// be empty, which left the editor blank and the reserved-name check useless.
	get := decodeObject(t, do(t, fixture.api, http.MethodGet, "/api/servers/local-1/local-runtime-config", ""))
	requireKeys(t, get, "serviceId", "manifestPath", "manifestYaml", "declaredEnv", "envFile",
		"inheritEnv", "envOverrides", "reservedNames")
	if get["serviceId"] != "local-1" {
		t.Fatalf("serviceId = %#v, want local-1", get["serviceId"])
	}
	manifestPath, _ := get["manifestPath"].(string)
	if !strings.HasSuffix(manifestPath, filepath.Join("local-1", "mcp.yaml")) {
		t.Fatalf("manifestPath = %q, want the discovered manifest", manifestPath)
	}
	manifestYAML, _ := get["manifestYaml"].(string)
	if !strings.Contains(manifestYAML, "startCommand") {
		t.Fatalf("manifestYaml = %q, want the manifest text", manifestYAML)
	}
	declared := get["declaredEnv"].(map[string]any)
	// Both the manifest env and the development env are declared, with the
	// development value winning.
	if declared["FROM_RUNTIME"] != "runtime" || declared["FROM_DEVELOPMENT"] != "development" {
		t.Fatalf("declaredEnv = %#v, want the merged manifest environment", declared)
	}
	if inherit := get["inheritEnv"].([]any); len(inherit) != 1 || inherit[0] != "CI" {
		t.Fatalf("inheritEnv = %#v, want the declared inheritance", inherit)
	}
	if envFile, _ := get["envFile"].(string); !strings.HasSuffix(envFile, ".env.local") {
		t.Fatalf("envFile = %q, want the resolved env file", envFile)
	}
	reserved := get["reservedNames"].([]any)
	if len(reserved) != 2 || reserved[0] != "PORT" || reserved[1] != "MCP_PORT" {
		t.Fatalf("reservedNames = %#v, want the supervisor-owned names", reserved)
	}

	put := decodeObject(t, do(t, fixture.api, http.MethodPut, "/api/servers/local-1/local-runtime-config",
		`{"envOverrides":{"FOO":{"kind":"literal","value":"baz"},"NEW":{"kind":"literal","value":"1"}}}`))
	overrides := put["envOverrides"].(map[string]any)
	if _, present := overrides["FOO"]; !present {
		t.Fatalf("envOverrides = %#v, want FOO preserved", overrides)
	}
	if _, present := overrides["NEW"]; !present {
		t.Fatalf("envOverrides = %#v, want NEW added", overrides)
	}

	// The local-source origin view is answered from the runtime store.
	origin := decodeObject(t, do(t, fixture.api, http.MethodGet, "/api/servers/local-1/origin", ""))
	if origin["origin"] != "source" {
		t.Fatalf("origin = %#v, want source", origin["origin"])
	}
	owners := origin["owners"].([]any)
	if len(owners) != 1 || owners[0] != "source" {
		t.Fatalf("owners = %#v, want [source]", owners)
	}
	requireError(t, do(t, fixture.api, http.MethodGet, "/api/servers/ghost/origin", ""),
		http.StatusNotFound, "Unknown MCP server")
}

// --- deletion cascade ----------------------------------------------------

func TestServerAndDeploymentDelete(t *testing.T) {
	t.Run("deployment-delete-keeps-history", func(t *testing.T) {
		fixture := newAPIFixture(t, false)
		useFileConfig(t, fixture, filepath.Join(fixture.dir, "platform-config.json"))
		recorder := do(t, fixture.api, http.MethodDelete, "/api/deployments/dep-1", "")
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", recorder.Code, recorder.Body.String())
		}
		deployment := decodeObject(t, recorder)
		if deployment["state"] != "stopped" {
			t.Fatalf("deployment = %#v, want the stopped record kept as history", deployment)
		}
	})

	t.Run("server-delete-purges-deployment", func(t *testing.T) {
		fixture := newAPIFixture(t, false)
		useFileConfig(t, fixture, filepath.Join(fixture.dir, "platform-config.json"))
		recorder := do(t, fixture.api, http.MethodDelete, "/api/servers/dep-1", "")
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", recorder.Code, recorder.Body.String())
		}
		body := decodeObject(t, recorder)
		if body["ok"] != true || body["deploymentRemoved"] != true || body["purged"] != true {
			t.Fatalf("delete = %#v, want {ok:true, deploymentRemoved:true, purged:true}", body)
		}
		// The record is gone: the deployments list must not keep projecting it.
		list := decodeArray(t, do(t, fixture.api, http.MethodGet, "/api/deployments", ""))
		if len(list) != 0 {
			t.Fatalf("deployments = %#v, want empty after the purge", list)
		}
	})

	t.Run("failed-config-write-does-not-delete-deployment", func(t *testing.T) {
		fixture := newAPIFixture(t, false)
		blockedParent := filepath.Join(fixture.dir, "blocked-parent")
		configPath := filepath.Join(blockedParent, "platform-config.json")
		useFileConfig(t, fixture, configPath)
		if err := os.Remove(configPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(blockedParent); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(blockedParent, []byte("not a directory"), 0o600); err != nil {
			t.Fatal(err)
		}
		response := do(t, fixture.api, http.MethodDelete, "/api/servers/dep-1", "")
		if response.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500 (body %q)", response.Code, response.Body.String())
		}
		deployment, err := fixture.plane.Deployments().Get(t.Context(), "dep-1")
		if err != nil || deployment == nil || deployment.State != seededDeployment().State {
			t.Fatalf("deployment changed after failed config write: %+v, %v", deployment, err)
		}
	})
}

func useFileConfig(t *testing.T, fixture *apiFixture, path string) {
	t.Helper()
	config := database.NewFileConfigStore(path)
	if _, err := config.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	fixture.plane.options.Config = config
}

// --- SSH public key ------------------------------------------------------

func TestSettingsSSHPublicKey(t *testing.T) {
	fixture := newAPIFixture(t, false)

	managed := decodeObject(t, do(t, fixture.api, http.MethodGet, "/api/settings/ssh-public-key", ""))
	requireKeys(t, managed, "secretRef", "managed", "publicKey")
	if managed["managed"] != true {
		t.Fatalf("managed = %#v, want the auto-generated platform key", managed)
	}
	if publicKey, _ := managed["publicKey"].(string); !strings.HasPrefix(publicKey, "ssh-ed25519 ") {
		t.Fatalf("publicKey = %#v, want an ssh-ed25519 authorized_keys line", managed["publicKey"])
	}

	// An explicit secretRef wins and is reported as unmanaged.
	operatorKeys := sshkeys.NewSSHKeyStore(sshkeys.SSHKeyStoreOptions{Root: t.TempDir()})
	keyPath, err := operatorKeys.EnsurePrivateKeyPath(context.Background())
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	privateKey, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read key: %v", err)
	}
	t.Setenv("TEST_SSH_PRIVATE_KEY", string(privateKey))
	explicit := decodeObject(t, do(t, fixture.api, http.MethodPost, "/api/settings/ssh-public-key",
		`{"secretRef":"env:TEST_SSH_PRIVATE_KEY"}`))
	if explicit["managed"] != false || explicit["secretRef"] != "env:TEST_SSH_PRIVATE_KEY" {
		t.Fatalf("explicit lookup = %#v, want managed:false for the operator key", explicit)
	}
	if publicKey, _ := explicit["publicKey"].(string); !strings.HasPrefix(publicKey, "ssh-ed25519 ") {
		t.Fatalf("publicKey = %#v, want an ssh-ed25519 line", explicit["publicKey"])
	}
}

// --- control_api_http.go helpers -----------------------------------------

func TestAPIBodyHelpers(t *testing.T) {
	api := NewControlAPI(ControlAPIOptions{Plane: NewControlPlane(PlaneOptions{})})
	t.Setenv("MAX_JSON_BODY_BYTES", "")

	t.Run("empty-body-is-object", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader(""))
		value, err := api.apiReadBody(request)
		if err != nil {
			t.Fatalf("apiReadBody error = %v", err)
		}
		object, ok := value.(map[string]any)
		if !ok || len(object) != 0 {
			t.Fatalf("value = %#v, want empty object", value)
		}
	})

	t.Run("json-null-stays-null", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader("null"))
		value, err := api.apiReadBody(request)
		if err != nil {
			t.Fatalf("apiReadBody error = %v", err)
		}
		if value != nil {
			t.Fatalf("value = %#v, want nil", value)
		}
	})

	t.Run("malformed-body-is-400", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader("{bad"))
		_, err := api.apiReadBody(request)
		var bodyErr *apiBodyError
		if !errors.As(err, &bodyErr) {
			t.Fatalf("error = %v, want *apiBodyError", err)
		}
		if bodyErr.status != http.StatusBadRequest || bodyErr.message != "Request body must be valid JSON" {
			t.Fatalf("bodyErr = %+v, want 400 Request body must be valid JSON", bodyErr)
		}
	})

	t.Run("content-length-oversized-is-413", func(t *testing.T) {
		t.Setenv("MAX_JSON_BODY_BYTES", "16")
		request := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader(strings.Repeat("x", 64)))
		request.Header.Set("Content-Length", "64")
		_, err := api.apiReadBody(request)
		var bodyErr *apiBodyError
		if !errors.As(err, &bodyErr) {
			t.Fatalf("error = %v, want *apiBodyError", err)
		}
		if bodyErr.status != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", bodyErr.status)
		}
		if bodyErr.message != "JSON request body exceeds 16 bytes" {
			t.Fatalf("message = %q, want the TS message", bodyErr.message)
		}
	})

	t.Run("stream-oversized-is-413", func(t *testing.T) {
		t.Setenv("MAX_JSON_BODY_BYTES", "16")
		request := httptest.NewRequest(http.MethodPost, "/api/x",
			io.NopCloser(strings.NewReader(strings.Repeat("x", 64))))
		request.ContentLength = 0
		_, err := api.apiReadBody(request)
		var bodyErr *apiBodyError
		if !errors.As(err, &bodyErr) || bodyErr.status != http.StatusRequestEntityTooLarge {
			t.Fatalf("error = %v, want a 413 apiBodyError", err)
		}
	})

	t.Run("limit-environment", func(t *testing.T) {
		if apiMaxJSONBodyBytes() != apiMaxJSONBodyBytesDefault {
			t.Fatalf("unset limit = %d, want %d", apiMaxJSONBodyBytes(), apiMaxJSONBodyBytesDefault)
		}
		t.Setenv("MAX_JSON_BODY_BYTES", "1024")
		if apiMaxJSONBodyBytes() != 1024 {
			t.Fatalf("configured limit = %d, want 1024", apiMaxJSONBodyBytes())
		}
		t.Setenv("MAX_JSON_BODY_BYTES", "junk")
		if apiMaxJSONBodyBytes() != apiMaxJSONBodyBytesDefault {
			t.Fatalf("junk limit = %d, want fallback", apiMaxJSONBodyBytes())
		}
	})

	t.Run("read-body-or-fail-answers-the-request", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader("{bad"))
		if _, ok := api.apiReadBodyOrFail(recorder, request); ok {
			t.Fatal("apiReadBodyOrFail returned ok, want failure")
		}
		requireError(t, recorder, http.StatusBadRequest, "Request body must be valid JSON")

		if apiBodyTooLargeMessage(7) != "JSON request body exceeds 7 bytes" {
			t.Fatalf("apiBodyTooLargeMessage = %q", apiBodyTooLargeMessage(7))
		}
	})
}

func TestAPIQueryHelpers(t *testing.T) {
	values := func(raw string) map[string][]string {
		request := httptest.NewRequest(http.MethodGet, "/api/x?"+raw, nil)
		return request.URL.Query()
	}

	if got := apiQueryInt(values("a=5"), "a", 1); got != 5 {
		t.Fatalf("apiQueryInt = %d, want 5", got)
	}
	if got := apiQueryInt(values(""), "a", 3); got != 3 {
		t.Fatalf("absent apiQueryInt = %d, want fallback 3", got)
	}
	if got := apiQueryInt(values("a=zz"), "a", 3); got != 3 {
		t.Fatalf("garbage apiQueryInt = %d, want fallback 3", got)
	}

	if got := apiQueryLines(values("lines=0"), "lines", 500, 5000); got != 1 {
		t.Fatalf("clamped low = %d, want 1", got)
	}
	if got := apiQueryLines(values("lines=99999"), "lines", 500, 5000); got != 5000 {
		t.Fatalf("clamped high = %d, want 5000", got)
	}
	if got := apiQueryLines(values(""), "lines", 500, 5000); got != 500 {
		t.Fatalf("fallback = %d, want 500", got)
	}
	if got := apiQueryLines(values("lines=99999"), "lines", 500, 0); got != 99999 {
		t.Fatalf("unbounded max = %d, want 99999", got)
	}

	if _, present := apiQueryOffset(values("")); present {
		t.Fatal("absent offset reported present, want false")
	}
	if offset, present := apiQueryOffset(values("offset=7")); !present || offset != 7 {
		t.Fatalf("offset = %d present = %v, want 7 true", offset, present)
	}
	if offset, present := apiQueryOffset(values("offset=-2")); !present || offset != 0 {
		t.Fatalf("negative offset = %d present = %v, want 0 true (clamped)", offset, present)
	}
	if offset, present := apiQueryOffset(values("offset=x")); !present || offset != 0 {
		t.Fatalf("garbage offset = %d present = %v, want 0 true", offset, present)
	}
}

func TestAPIJSONWriting(t *testing.T) {
	t.Run("no-html-escaping-and-no-trailing-newline", func(t *testing.T) {
		encoded, err := apiEncodeJSON(map[string]string{"markup": "<b>&</b>"})
		if err != nil {
			t.Fatalf("apiEncodeJSON error = %v", err)
		}
		if string(encoded) != `{"markup":"<b>&</b>"}` {
			t.Fatalf("encoded = %s, want JSON.stringify output without HTML escaping", encoded)
		}
	})

	t.Run("write-json-shape", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		apiWriteJSON(recorder, http.StatusOK, map[string]string{"status": "ok"})
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", recorder.Code)
		}
		if got := recorder.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
			t.Fatalf("Content-Type = %q", got)
		}
		if got := recorder.Body.String(); got != `{"status":"ok"}` {
			t.Fatalf("body = %q", got)
		}
	})

	t.Run("encode-failure-fallback", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		apiWriteJSON(recorder, http.StatusOK, make(chan int))
		if recorder.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", recorder.Code)
		}
		if got := recorder.Body.String(); got != `{"error":"Failed to encode response"}` {
			t.Fatalf("body = %q", got)
		}
	})
}

func TestAPISmallHelpers(t *testing.T) {
	if object := apiObjectBody(map[string]any{"a": 1}); object == nil {
		t.Fatal("apiObjectBody(map) = nil")
	}
	if object := apiObjectBody([]any{}); object != nil {
		t.Fatalf("apiObjectBody(slice) = %#v, want nil", object)
	}
	if object := apiObjectBody(nil); object != nil {
		t.Fatalf("apiObjectBody(nil) = %#v, want nil", object)
	}

	if value, ok := apiStringField(map[string]any{"name": "x"}, "name"); !ok || value != "x" {
		t.Fatalf("apiStringField = %q %v, want x true", value, ok)
	}
	if _, ok := apiStringField(map[string]any{"name": 1}, "name"); ok {
		t.Fatal("apiStringField accepted a non-string")
	}

	positive := []struct {
		value any
		want  bool
	}{{float64(1.5), true}, {float64(0), false}, {float64(-1), false}, {"2", false}, {nil, false}}
	for _, testCase := range positive {
		if _, ok := apiPositiveNumber(testCase.value); ok != testCase.want {
			t.Fatalf("apiPositiveNumber(%#v) = %v, want %v", testCase.value, ok, testCase.want)
		}
	}
	if _, ok := apiPositiveNumber(math.Inf(1)); ok {
		t.Fatal("apiPositiveNumber accepted a non-finite value")
	}

	request := httptest.NewRequest(http.MethodGet, "/api/x", nil)
	request.Header.Set("X-Request-ID", "  caller-id  ")
	if got := apiRequestID(request); got != "caller-id" {
		t.Fatalf("apiRequestID = %q, want the trimmed caller id", got)
	}
	generated := apiRequestID(httptest.NewRequest(http.MethodGet, "/api/x", nil))
	if _, err := uuid.Parse(generated); err != nil {
		t.Fatalf("generated request id %q is not a UUID: %v", generated, err)
	}

	request.Header.Set("x-mcp-playground-authorization", "Bearer playground")
	if got := apiSimulatedUserCredential(request); got.Authorization != "Bearer playground" {
		t.Fatalf("apiSimulatedUserCredential = %#v", got)
	}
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
func TestServerOriginLocalModeIsNotGated(t *testing.T) {
	dir := t.TempDir()
	store := runtime.NewLocalRuntimeConfigStore(database.NewFileDocStore(
		filepath.Join(dir, "local-runtime.json"),
		runtime.CreateDefaultLocalRuntimeConfig, runtime.NormalizeLocalRuntimeConfig))
	if err := store.Load(context.Background()); err != nil {
		t.Fatalf("load local runtime config: %v", err)
	}
	if err := store.Set(context.Background(), "local-1",
		contracts.DeploymentEnvOverrides{"FOO": {Kind: "literal", Value: "bar"}}); err != nil {
		t.Fatalf("seed local runtime config: %v", err)
	}

	api := NewControlAPI(ControlAPIOptions{
		Plane: NewControlPlane(PlaneOptions{
			LocalRuntime: store,
			Hosting: platform.HostingModeInfo{
				Mode:       platform.HostingLocal,
				DetectedBy: "explicit",
				Capabilities: platform.Capabilities{
					LocalSupervisor: true,
				},
			},
		}),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})

	known := do(t, api, http.MethodGet, "/api/servers/local-1/origin", "")
	if known.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", known.Code, known.Body.String())
	}
	body := decodeObject(t, known)
	if body["origin"] != "source" {
		t.Fatalf("origin = %#v, want source", body["origin"])
	}

	// The route is still gated when there is no local-runtime store to answer
	// from, which is the case the capability check exists for.
	requireError(t, do(t, api, http.MethodGet, "/api/servers/ghost/origin", ""),
		http.StatusNotFound, "Unknown MCP server")
}

// TestServerCheckProbesWithTheControlCredential pins two halves of the check
// route.
//
// The probe used to open a client with no Authorization at all, so against an
// authenticated Gateway every check reported the service as unreachable; the
// TypeScript probes with the Manager's long-lived control-credential client.
// It also sent `ping` unconditionally, which a modern-era peer is not required
// to answer — the TypeScript calls `discover()` for that era.
func TestServerCheckProbesWithTheControlCredential(t *testing.T) {
	fixture := newAPIFixture(t, false)
	response := do(t, fixture.api, http.MethodPost, "/api/servers/demo/check", "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", response.Code, response.Body.String())
	}
	body := decodeObject(t, response)
	checks, ok := body["checks"].([]any)
	if !ok {
		t.Fatalf("checks = %#v, want a report", body["checks"])
	}
	var probeCheck map[string]any
	for _, entry := range checks {
		candidate, _ := entry.(map[string]any)
		if candidate["id"] == "probe" {
			probeCheck = candidate
		}
	}
	if probeCheck == nil {
		t.Fatalf("no probe check in %#v", checks)
	}
	if probeCheck["status"] != "pass" {
		t.Fatalf("probe check = %#v, want pass", probeCheck)
	}

	// The probe authenticated as the Manager, not as an anonymous caller.
	var sawCredential bool
	for _, authorization := range fixture.gateway.authorizationsSeen() {
		if strings.HasPrefix(authorization, "Bearer ") && len(authorization) > len("Bearer ") {
			sawCredential = true
		}
	}
	if !sawCredential {
		t.Fatalf("the check probe presented no credential: %v", fixture.gateway.authorizationsSeen())
	}
}
