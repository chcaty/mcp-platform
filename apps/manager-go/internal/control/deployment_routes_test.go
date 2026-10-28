package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/gatewayregistry"
	"github.com/mcp-platform/manager/internal/gatewaystate"
	"github.com/mcp-platform/manager/internal/runtime"
	"github.com/mcp-platform/manager/internal/testfixture"
)

// seededDeployments builds a deployment manager holding the given records, which
// is what startup recovery leaves behind before the route registry is loaded.
func seededDeployments(t *testing.T, ctx context.Context, records map[string]contracts.Deployment) *runtime.DeploymentManager {
	t.Helper()
	store := database.NewFileDocStore(
		filepath.Join(t.TempDir(), "deployments.json"),
		runtime.CreateDefaultDeployments,
		runtime.NormalizeDeploymentsDocument,
	)
	manager := runtime.NewDeploymentManager(runtime.DeploymentManagerOptions{
		Store:        store,
		Driver:       &publishingDriver{},
		Catalog:      publishingCatalog{},
		LogDirectory: t.TempDir(),
	})
	if _, err := store.Load(ctx); err != nil {
		t.Fatalf("load: %v", err)
	}
	if _, err := store.Mutate(ctx, func(document *runtime.DeploymentsDocument) error {
		for id, record := range records {
			document.Deployments[id] = record
		}
		return nil
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return manager
}

// TestStartupRegistersDeployedServers pins what every Manager restart used to lose.
//
// A deployment's gateway registration is written by the deployment API handlers,
// and startup recovery is not an API call. So a healthy instance kept serving
// through the Gateway — publishRoutes merges DeploymentRoutes into the published
// snapshot on its own — while missing from the route registry behind
// GET /api/servers, which is the Console's server list. The route only came back
// on the next deploy action.
func TestStartupRegistersDeployedServers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// The registry connects to the Gateway, not to the downstream server, so the
	// test stands in for the Gateway's MCP endpoint.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
			"protocolVersion": "2026-07-28",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "deployed", "version": "1.0.0"},
		}})
	}))
	defer server.Close()

	deployments := seededDeployments(t, ctx, map[string]contracts.Deployment{
		"weather": {
			ID: "weather", RepoID: "repo", McpID: "weather", State: contracts.DeploymentHealthy,
			Image: "registry.local/weather:v1", InternalURL: "http://10.0.0.9:8000/mcp",
			Runtime: &contracts.McpRuntimeSpec{Port: 8000, McpPath: "/mcp"},
		},
		"retired": {
			ID: "retired", RepoID: "repo", McpID: "retired", State: contracts.DeploymentStopped,
			Image: "registry.local/retired:v1", InternalURL: "http://10.0.0.9:8001/mcp",
			Runtime: &contracts.McpRuntimeSpec{Port: 8001, McpPath: "/mcp"},
		},
	})
	registry := gatewayregistry.NewRegistry(gatewayregistry.RegistryOptions{GatewayBaseURL: server.URL})
	defer func() { _ = registry.CloseAll(ctx) }()
	plane := New(Options{Registry: registry, Deployments: deployments})

	plane.registerDeploymentRoutes(ctx)

	snapshot, ok := registry.Get("weather")
	if !ok {
		t.Fatalf("a healthy deployment was not registered: %+v", registry.List())
	}
	if snapshot.Status != gatewaystate.ServerConnected {
		t.Fatalf("status = %v (%s), want connected", snapshot.Status, snapshot.Error)
	}
	if snapshot.Config.URL != "http://10.0.0.9:8000/mcp" {
		t.Fatalf("registered url = %q, want the deployment internal url", snapshot.Config.URL)
	}
	if _, ok := registry.Get("retired"); ok {
		t.Fatal("a stopped deployment must not be registered")
	}
}

func TestDeploymentSyncStoresGatewayVerification(t *testing.T) {
	ctx := context.Background()
	deployment := testfixture.Deployment()
	manager := seededDeployments(t, ctx, map[string]contracts.Deployment{deployment.ID: deployment})
	gateway := testfixture.NewGateway(t)
	registry := gatewayregistry.NewRegistry(gatewayregistry.RegistryOptions{GatewayBaseURL: gateway.URL})
	t.Cleanup(func() { _ = registry.CloseAll(ctx) })
	plane := New(Options{Registry: registry, Deployments: manager})

	plane.SyncDeploymentServers(ctx, &deployment, nil)
	stored, err := manager.Get(ctx, deployment.ID)
	if err != nil || stored == nil || stored.Verification == nil {
		t.Fatalf("verification = %+v, error = %v", stored, err)
	}
	if stored.Verification.Status != "passed" || len(stored.Verification.Endpoints) != 1 || stored.Verification.Endpoints[0].ServerID != deployment.ID {
		t.Fatalf("Gateway verification = %+v", stored.Verification)
	}
	if deployment.Verification == nil || deployment.Verification.Status != "passed" {
		t.Fatalf("API response was not updated: %+v", deployment)
	}
}

// TestStartupReRegistrationKeepsConfiguredRoutes pins that the startup pass only
// adds: an operator-configured route must survive it untouched.
func TestStartupReRegistrationKeepsConfiguredRoutes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
			"protocolVersion": "2026-07-28",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "route", "version": "1.0.0"},
		}})
	}))
	defer server.Close()

	registry := gatewayregistry.NewRegistry(gatewayregistry.RegistryOptions{GatewayBaseURL: server.URL})
	defer func() { _ = registry.CloseAll(ctx) }()
	if _, err := registry.Reload(ctx, "external-echo", contracts.McpServerConfig{
		DisplayName: "external-echo", Transport: "http", URL: "http://echo.internal:3999/mcp", Enabled: true, Expose: true,
	}); err != nil {
		t.Fatalf("register the configured route: %v", err)
	}

	// No deployment claims the configured id, and the pass must not drop it.
	deployments := seededDeployments(t, ctx, map[string]contracts.Deployment{})
	plane := New(Options{Registry: registry, Deployments: deployments})
	plane.registerDeploymentRoutes(ctx)

	if _, ok := registry.Get("external-echo"); !ok {
		t.Fatalf("the startup pass dropped an operator-configured route: %+v", registry.List())
	}
}
