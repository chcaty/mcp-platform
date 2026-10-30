package adminapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/control"
	"github.com/mcp-platform/manager/internal/platform"
	"github.com/mcp-platform/manager/internal/testfixture"
)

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
		expected, err := json.Marshal([]apiDeploymentView{{Deployment: testfixture.Deployment(), Actions: contracts.DeploymentActions{
			Retry:    contracts.ActionAvailability{Reason: "deployment_not_retryable"},
			Rollback: contracts.ActionAvailability{Reason: "rollback_unavailable"},
			Remove:   contracts.ActionAvailability{Allowed: true},
		}}})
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
		expected, err := json.Marshal([]apiBuildView{{BuildJob: testfixture.BuildJob(), Actions: contracts.BuildActions{
			Cancel: contracts.ActionAvailability{Reason: "build_not_cancelable"},
			Retry:  contracts.ActionAvailability{Reason: "build_not_retryable"},
			Deploy: contracts.ActionAvailability{Allowed: true},
		}}})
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
		requireKeys(t, body, "gateway", "buildkit", "registry")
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
		// The registry indicator answers for the namespace the build path pushes
		// to. This fixture never sets IMAGE_NAMESPACE, so the derived registry is
		// the unreachable default and the probe must say so instead of inventing
		// a healthy registry.
		registry := body["registry"].(map[string]any)
		requireKeys(t, registry, "host", "url", "status", "latencyMs")
		if registry["status"] != "error" {
			t.Fatalf("registry = %#v, want error without a reachable IMAGE_NAMESPACE", registry)
		}
		if registry["error"] == nil || registry["error"] == "" {
			t.Fatalf("registry = %#v, want an error reason", registry)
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
		requireKeys(t, body, "authentication", "canManage")
		if body["authentication"] != "trusted-entrypoint" || body["canManage"] != true {
			t.Fatalf("me = %#v, want Console entrypoint capabilities", body)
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
	api := New(Options{
		Plane:  control.New(control.Options{}),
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

// TestInfraStatusProbesTheImageRegistry checks the registry indicator against a
// real registry endpoint: the address must come from the image namespace the
// build path itself uses, so the Settings page cannot show a green dot for a
// registry nothing pushes to.
func TestInfraStatusProbesTheImageRegistry(t *testing.T) {
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(registry.Close)

	host := strings.TrimPrefix(registry.URL, "http://")
	t.Setenv("IMAGE_NAMESPACE", host+"/mcp")
	fixture := newAPIFixture(t, false)

	body := decodeObject(t, do(t, fixture.api, http.MethodGet, "/api/settings/infra-status", ""))
	status := body["registry"].(map[string]any)
	if status["status"] != "ok" {
		t.Fatalf("registry = %#v, want status ok", status)
	}
	if status["host"] != host {
		t.Fatalf("registry host = %#v, want %q", status["host"], host)
	}
	if status["url"] != "http://"+host+"/v2/" {
		t.Fatalf("registry url = %#v, want the plain-HTTP endpoint", status["url"])
	}
	if detail, _ := status["detail"].(string); !strings.Contains(detail, "anonymous") {
		t.Fatalf("registry detail = %#v, want an anonymous-access note", status["detail"])
	}
}
