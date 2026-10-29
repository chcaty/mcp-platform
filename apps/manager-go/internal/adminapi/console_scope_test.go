package adminapi

import (
	"net/http"
	"testing"
)

func TestConsoleControlAPIHasNoAccountSession(t *testing.T) {
	f := newAPIFixture(t, false)
	response := do(t, f.api, http.MethodGet, "/api/me", "")
	me := decodeObject(t, response)
	if response.Code != http.StatusOK || me["canManage"] != true {
		t.Fatalf("Console identity = %d %#v", response.Code, me)
	}
	for _, field := range []string{"id", "username", "role", "issuer", "mcpIds"} {
		if _, exists := me[field]; exists {
			t.Errorf("Console identity retained account or model context %q: %#v", field, me)
		}
	}
	if len(response.Result().Cookies()) != 0 {
		t.Fatal("Console created an account session")
	}
	servers := decodeArray(t, do(t, f.api, http.MethodGet, "/api/servers", ""))
	if len(servers) < 2 {
		t.Fatalf("Console lost full server inventory: %#v", servers)
	}
	for _, path := range []string{"/api/auth/status", "/api/auth/setup", "/api/auth/login", "/api/auth/logout", "/api/accounts", "/api/accounts/old-account"} {
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete} {
			response := do(t, f.api, method, path, `{}`)
			requireError(t, response, http.StatusNotFound, "Not found")
			if len(response.Result().Cookies()) != 0 {
				t.Fatalf("removed route %s %s created a session", method, path)
			}
		}
	}
}

func TestModelGrantScopesViewsAndExistingDeploymentTargets(t *testing.T) {
	f := newAPIFixture(t, false)
	grant := scopedTestGrant("demo")
	servers := decodeArray(t, scopedSecretRequest(f.api, grant, http.MethodGet, "/api/servers", ""))
	if len(servers) != 1 || servers[0].(map[string]any)["id"] != "demo" {
		t.Fatalf("authorized servers = %#v, want demo only", servers)
	}
	for _, path := range []string{"/api/deployments", "/api/pipelines"} {
		response := scopedSecretRequest(f.api, grant, http.MethodPost, path, `{"repoId":"repo-1","mcpId":"demo","tag":"latest","id":"dep-1"}`)
		requireError(t, response, http.StatusForbidden, "MCP is outside the authorization code scope")
	}
	if jobs := decodeArray(t, scopedSecretRequest(f.api, grant, http.MethodGet, "/api/builds", "")); len(jobs) != 0 {
		t.Fatalf("model saw builds owned by another MCP: %#v", jobs)
	}
	if deployments := decodeArray(t, scopedSecretRequest(f.api, grant, http.MethodGet, "/api/deployments", "")); len(deployments) != 0 {
		t.Fatalf("model saw deployments owned by another MCP: %#v", deployments)
	}
}
