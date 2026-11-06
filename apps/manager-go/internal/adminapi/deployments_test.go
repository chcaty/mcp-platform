package adminapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/control"
	"github.com/mcp-platform/manager/internal/deploy"
	localprocess "github.com/mcp-platform/manager/internal/hosting/local/process"
	"github.com/mcp-platform/manager/internal/platform"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
	"github.com/mcp-platform/manager/internal/testfixture"
)

func TestDeploymentActionsPreserveHistoricalReleaseIDs(t *testing.T) {
	f := newAPIFixture(t, false)
	legacy := testfixture.Deployment()
	legacy.ReleaseID = "old-current"
	legacy.Runtime = &contracts.McpRuntimeSpec{Port: 8080, McpPath: "/mcp"}
	legacy.PreviousRevision = &contracts.DeploymentRevision{
		RepoID: legacy.RepoID, McpID: legacy.McpID, ReleaseID: "old-previous", Image: legacy.PreviousImage, Runtime: legacy.Runtime,
	}
	path := filepath.Join(f.dir, "historical-deployments.json")
	testfixture.WriteDocument(t, path, deploy.Document{Version: 1, Deployments: map[string]contracts.Deployment{legacy.ID: legacy}})
	f.configure(func(options *control.Options) {
		options.Deployments = deploy.New(deploy.Options{
			Store: docstore.NewFile(path, deploy.DefaultDocument, deploy.NormalizeDocument), Driver: fakeDriver{},
		})
	})
	for _, operation := range []struct{ method, suffix, current, previous, image string }{
		{http.MethodGet, "", legacy.ReleaseID, legacy.PreviousRevision.ReleaseID, legacy.Image},
		{http.MethodPost, "/retry", legacy.ReleaseID, legacy.PreviousRevision.ReleaseID, legacy.Image},
		{http.MethodPost, "/rollback", legacy.PreviousRevision.ReleaseID, legacy.ReleaseID, legacy.PreviousImage},
	} {
		response := do(t, f.api, operation.method, "/api/deployments/"+legacy.ID+operation.suffix, "")
		var view contracts.Deployment
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &view) != nil ||
			view.State != contracts.DeploymentHealthy || view.Image != operation.image || view.ReleaseID != operation.current || view.PreviousRevision == nil || view.PreviousRevision.ReleaseID != operation.previous {
			t.Fatalf("historical deployment %s%s: %d %s", operation.method, operation.suffix, response.Code, response.Body.String())
		}
	}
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

// --- local runtime configuration -----------------------------------------

func TestLocalRuntimeConfigRoutes(t *testing.T) {
	fixture := newAPIFixture(t, true)
	fixture.configure(func(options *control.Options) {
		options.Hosting = platform.HostingModeInfo{
			Mode:         platform.HostingLocal,
			Capabilities: platform.Capabilities{LocalSupervisor: true},
		}
	})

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
		if err != nil || deployment == nil || deployment.State != testfixture.Deployment().State {
			t.Fatalf("deployment changed after failed config write: %+v, %v", deployment, err)
		}
	})
}

func TestServerOriginLocalModeIsNotGated(t *testing.T) {
	dir := t.TempDir()
	store := localprocess.NewConfigStore(docstore.NewFile(
		filepath.Join(dir, "local-runtime.json"),
		localprocess.DefaultConfig, localprocess.NormalizeConfig))
	if err := store.Load(context.Background()); err != nil {
		t.Fatalf("load local runtime config: %v", err)
	}
	if err := store.Set(context.Background(), "local-1",
		contracts.DeploymentEnvOverrides{"FOO": {Kind: "literal", Value: "bar"}}); err != nil {
		t.Fatalf("seed local runtime config: %v", err)
	}

	api := New(Options{
		Plane: control.New(control.Options{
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
	for _, authorization := range fixture.gateway.AuthorizationsSeen() {
		if strings.HasPrefix(authorization, "Bearer ") && len(authorization) > len("Bearer ") {
			sawCredential = true
		}
	}
	if !sawCredential {
		t.Fatalf("the check probe presented no credential: %v", fixture.gateway.AuthorizationsSeen())
	}
}
