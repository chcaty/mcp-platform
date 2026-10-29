package adminapi

import (
	"net/http"
	"testing"

	"github.com/mcp-platform/manager/internal/platform"
)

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
		// Console capabilities and settings.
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
