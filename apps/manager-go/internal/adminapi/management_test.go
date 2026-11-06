package adminapi

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/authorization"
	"github.com/mcp-platform/manager/internal/control"
	"github.com/mcp-platform/manager/internal/deploy"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
	"github.com/mcp-platform/manager/internal/testfixture"
)

func managementTestGrant(ids []string, permissions ...string) *authorization.Grant {
	return &authorization.Grant{Record: authorization.Record{
		ID: "test-grant", Name: "Model", Enabled: true, MCPIDs: ids, Permissions: permissions,
	}}
}

func TestManagementExecutorRejectsUntrustedArgumentsAndTools(t *testing.T) {
	f := newAPIFixture(t, false)
	grant := managementTestGrant([]string{"svc-1"}, authorization.PermissionDeploy, authorization.PermissionPublish)
	for _, test := range []struct {
		tool, args string
	}{
		{"http_request", `{"method":"POST","url":"/api/authorization-codes"}`},
		{"build_mcp", `{"repoId":"repo-1","mcpId":"svc-1","ref":"main"}`},
		{"create_pipeline", `{"repoId":"repo-1","mcpId":"svc-1","ref":"main"}`},
		{"deploy_mcp", `{"repoId":"repo-1","mcpId":"svc-1","tag":"tag","envOverrides":{"KEY":{"kind":"secret","secretRef":"env:PRIVATE"}}}`},
		{"deploy_mcp", `{"repoId":"repo-1","mcpId":"svc-1","tag":"tag","image":"attacker/image"}`},
		{"retry_deployment", `{"deploymentId":"dep-1","mcpId":"svc-1"}`},
		{"read_deployment_log", `{"deploymentId":"../secrets"}`},
		{"read_deployment_log", `{"deploymentId":"dep-1?purgeStorage=true"}`},
		{"read_build_log", `{"buildId":"job-1","lines":2001}`},
		{"read_build_log", `{"buildId":"job-1","byteOffset":-1}`},
		{"read_build_log", `{"buildId":"job-1","lineOffset":-1}`},
		{"read_build_log", `{"buildId":"job-1","generation":"old","lineOffset":1}`},
		{"list_deployments", `{"mcpId":"svc-1"}`},
		{"list_builds", `null`},
		{"list_mcps", `{"path":"/api/accounts"}`},
	} {
		t.Run(test.tool+test.args, func(t *testing.T) {
			if result, err := f.api.Execute(t.Context(), test.tool, json.RawMessage(test.args), grant); err == nil {
				t.Fatalf("unsafe request accepted: %#v", result)
			}
		})
	}
}

func TestManagementExecutorRequiresValidGrantAndWritePermission(t *testing.T) {
	f := newAPIFixture(t, false)
	expired := time.Now().Add(-time.Second)
	for _, grant := range []*authorization.Grant{
		nil,
		{},
		{Record: authorization.Record{Enabled: true}},
		{Record: authorization.Record{Enabled: true, MCPIDs: []string{"svc-1"}, ExpiresAt: &expired}},
	} {
		if _, err := f.api.Execute(t.Context(), "list_builds", json.RawMessage(`{}`), grant); err == nil {
			t.Fatal("invalid grant allowed model access")
		}
	}
	for _, tool := range []string{"build_mcp", "deploy_mcp", "create_pipeline", "retry_deployment", "rollback_deployment"} {
		grant := managementTestGrant([]string{"svc-1"}, authorization.PermissionPublish)
		if _, err := f.api.Execute(t.Context(), tool, json.RawMessage(`{}`), grant); err == nil || !strings.Contains(err.Error(), "deploy") {
			t.Fatalf("%s allowed without deploy permission: %v", tool, err)
		}
	}
	grant := managementTestGrant([]string{"demo"}, authorization.PermissionDeploy)
	if _, err := f.api.Execute(t.Context(), "publish_tools", json.RawMessage(`{"publicationId":"pub-1"}`), grant); err == nil || !strings.Contains(err.Error(), "publish") {
		t.Fatalf("publication allowed without publish permission: %v", err)
	}
}

func TestManagementLogsUsePersistedMCPOwnership(t *testing.T) {
	f := newAPIFixture(t, false)
	for _, test := range []struct {
		tool, args, alias string
	}{
		{"read_build_log", `{"buildId":"job-1","lines":1}`, "job-1"},
		{"read_deployment_log", `{"deploymentId":"dep-1","lines":1}`, "dep-1"},
	} {
		aliasGrant := managementTestGrant([]string{test.alias}, authorization.PermissionDeploy)
		if result, err := f.api.Execute(t.Context(), test.tool, json.RawMessage(test.args), aliasGrant); err == nil {
			t.Fatalf("entity ID impersonated its owning MCP: %#v", result)
		}
		ownerGrant := managementTestGrant([]string{"svc-1"}, authorization.PermissionDeploy)
		result, err := f.api.Execute(t.Context(), test.tool, json.RawMessage(test.args), ownerGrant)
		if err != nil {
			t.Fatalf("authorized log denied: %v", err)
		}
		lines := result.(map[string]any)["lines"].([]any)
		if len(lines) != 1 {
			t.Fatalf("log line limit ignored: %#v", result)
		}
	}
}

func TestManagementLogTailAndLegacyOffset(t *testing.T) {
	f := newAPIFixture(t, false)
	grant := managementTestGrant([]string{"svc-1"})
	for _, tc := range []struct{ tool, args, want string }{
		{"read_build_log", `{"buildId":"job-1","lines":1}`, "line3"},
		{"read_build_log", `{"buildId":"job-1","lines":1,"lineOffset":1}`, "line2"},
		{"read_deployment_log", `{"deploymentId":"dep-1","lines":1}`, "op2"},
		{"read_deployment_log", `{"deploymentId":"dep-1","lines":1,"lineOffset":0}`, "op1"},
	} {
		t.Run(tc.tool+"/"+tc.want, func(t *testing.T) {
			result, err := f.api.Execute(t.Context(), tc.tool, json.RawMessage(tc.args), grant)
			if err != nil {
				t.Fatal(err)
			}
			lines := result.(map[string]any)["lines"].([]any)
			if len(lines) != 1 || lines[0] != tc.want {
				t.Errorf("lines = %v, want [%s]", lines, tc.want)
			}
		})
	}
}

func TestManagementListsFilterScopeAndHideRuntimeSecrets(t *testing.T) {
	f := newAPIFixture(t, false)
	current := testfixture.Deployment()
	current.Runtime = &contracts.McpRuntimeSpec{Env: map[string]string{"PRIVATE": "secret-runtime-value"}}
	current.EnvOverrides = contracts.DeploymentEnvOverrides{"PRIVATE": {Kind: "secret", SecretRef: "env:PRIVATE_VALUE"}}
	other := current
	other.ID, other.McpID = "hidden-instance", "hidden-mcp"
	store := docstore.NewFile("", deploy.DefaultDocument, deploy.NormalizeDocument)
	if _, err := store.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Mutate(t.Context(), func(document *deploy.Document) error {
		document.Deployments = map[string]contracts.Deployment{current.ID: current, other.ID: other}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	manager := deploy.New(deploy.Options{Store: store, Driver: fakeDriver{}, Catalog: testfixture.Catalog{}})
	f.configure(func(options *control.Options) { options.Deployments = manager })
	grant := managementTestGrant([]string{"svc-1"}, authorization.PermissionDeploy)
	result, err := f.api.Execute(t.Context(), "list_deployments", json.RawMessage(`{}`), grant)
	if err != nil {
		t.Fatal(err)
	}
	items := result.([]any)
	if len(items) != 1 || items[0].(map[string]any)["mcpId"] != "svc-1" {
		t.Fatalf("list exposed an unassigned MCP: %#v", result)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"secret-runtime-value", "PRIVATE_VALUE", "envOverrides", "runtime", "internalUrl", "previousRevision"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("model result exposed %s: %s", forbidden, encoded)
		}
	}
	builds, err := f.api.Execute(t.Context(), "list_builds", json.RawMessage(`{}`), managementTestGrant([]string{"another-mcp"}, authorization.PermissionDeploy))
	if err != nil || len(builds.([]any)) != 0 {
		t.Fatalf("unassigned build visible: result=%#v err=%v", builds, err)
	}
}

func TestManagementPublicationChecksEverySourceAndEndpointOwner(t *testing.T) {
	f := newAPIFixture(t, false)
	publication := *f.publications.Get("pub-1")
	if err := f.api.authorizeManagementPublication(t.Context(), managementTestGrant([]string{"pub-1"}, authorization.PermissionPublish), publication); err == nil {
		t.Fatal("publication ID granted access to unrelated source MCP")
	}
	if err := f.api.authorizeManagementPublication(t.Context(), managementTestGrant([]string{"demo"}, authorization.PermissionPublish), publication); err != nil {
		t.Fatalf("authorized source denied: %v", err)
	}
	publication.Draft = append(publication.Draft, contracts.ToolPublicationDraftBinding{
		ExposedName: "other", SourceServerID: "offdemo", SourceToolName: "echo",
	})
	if err := f.api.authorizeManagementPublication(t.Context(), managementTestGrant([]string{"demo"}, authorization.PermissionPublish), publication); err == nil {
		t.Fatal("partially authorized publication was allowed")
	}
	deployment := testfixture.Deployment()
	deployment.Endpoints = []contracts.McpEndpoint{{ID: "endpoint-one", Path: "/one"}, {ID: "endpoint-two", Path: "/two"}}
	path := filepath.Join(f.dir, "multi-deployments.json")
	testfixture.WriteDocument(t, path, deploy.Document{Version: 1, Deployments: map[string]contracts.Deployment{deployment.ID: deployment}})
	manager := deploy.New(deploy.Options{Store: docstore.NewFile(path, deploy.DefaultDocument, deploy.NormalizeDocument), Driver: fakeDriver{}, Catalog: testfixture.Catalog{}})
	f.configure(func(options *control.Options) { options.Deployments = manager })
	publication.Draft = []contracts.ToolPublicationDraftBinding{{ExposedName: "echo", SourceServerID: "endpoint-one", SourceToolName: "echo"}}
	if err := f.api.authorizeManagementPublication(t.Context(), managementTestGrant([]string{"endpoint-one"}, authorization.PermissionPublish), publication); err == nil {
		t.Fatal("endpoint alias bypassed owning MCP scope")
	}
	if err := f.api.authorizeManagementPublication(t.Context(), managementTestGrant([]string{"svc-1"}, authorization.PermissionPublish), publication); err != nil {
		t.Fatalf("owning MCP did not authorize its endpoint: %v", err)
	}
}

func TestManagementPublicationDispatchAndRecoveryGuard(t *testing.T) {
	f := newAPIFixture(t, false)
	grant := managementTestGrant([]string{"demo"}, authorization.PermissionPublish)
	result, err := f.api.Execute(t.Context(), "publish_tools", json.RawMessage(`{"publicationId":"pub-1"}`), grant)
	if err != nil {
		t.Fatal(err)
	}
	object := result.(map[string]any)
	if object["id"] != "pub-1" || object["activeRevision"] == nil || object["draft"] != nil {
		t.Fatalf("unexpected model publication result: %#v", result)
	}
	f.configure(func(options *control.Options) { options.Config = nil })
	if err := f.plane.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.api.Execute(t.Context(), "retry_deployment", json.RawMessage(`{"deploymentId":"dep-1"}`), managementTestGrant([]string{"svc-1"}, authorization.PermissionDeploy)); err == nil || !strings.Contains(err.Error(), "recovery") {
		t.Fatalf("MCP mutation bypassed startup recovery guard: %v", err)
	}
	if _, err := f.api.Execute(t.Context(), "list_builds", json.RawMessage(`{}`), managementTestGrant([]string{"svc-1"}, authorization.PermissionDeploy)); err != nil {
		t.Fatalf("recovery blocked authorized reads: %v", err)
	}
}

func TestManagementUnknownToolNeverDispatches(t *testing.T) {
	api := New(Options{Plane: control.New(control.Options{})})
	called := false
	api.route = http.NewServeMux()
	api.route.HandleFunc("/api/authorization-codes", func(w http.ResponseWriter, r *http.Request) { called = true })
	_, err := api.Execute(t.Context(), "POST /api/authorization-codes", json.RawMessage(`{}`), managementTestGrant([]string{"demo"}, authorization.PermissionPublish))
	if err == nil || called {
		t.Fatal("unknown tool dispatched an unlisted management operation")
	}
}

func TestManagementProjectionOmitsOldPublicationAndManifest(t *testing.T) {
	for _, test := range []struct {
		tool string
		body string
	}{
		{"build_mcp", `{"id":"b","mcpId":"demo","manifest":{"runtime":{"env":{"secret":"value"}}}}`},
		{"create_pipeline", `{"id":"p","mcpId":"demo","envOverrides":{"secret":{"kind":"secret","secretRef":"env:PRIVATE"}}}`},
		{"publish_tools", `{"id":"pub","activeRevision":{"revision":2,"tools":[]},"previousRevision":{"tools":[{"sourceServerId":"hidden"}]}}`},
	} {
		var input any
		if err := json.Unmarshal([]byte(test.body), &input); err != nil {
			t.Fatal(err)
		}
		output, err := json.Marshal(projectManagementResult(test.tool, input))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(output), "secret") || strings.Contains(string(output), "hidden") || strings.Contains(string(output), "manifest") {
			t.Fatalf("model projection leaked privileged configuration: %s", output)
		}
	}
}
