package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/accounts"
	"github.com/mcp-platform/manager/internal/control"
	"github.com/mcp-platform/manager/internal/testfixture"
)

func TestActionViewsAcrossHistoryAndDetails(t *testing.T) {
	f := newAPIFixture(t, false)
	for _, path := range []string{
		"/api/builds", "/api/builds?repoId=repo-1&limit=5", "/api/builds/job-1",
		"/api/deployments", "/api/deployments?repoId=repo-1&limit=5", "/api/deployments?repoId=repo-1&mcpId=svc-1&current=true", "/api/deployments/dep-1",
		"/api/pipelines", "/api/pipelines/pipe-1",
	} {
		t.Run(path, func(t *testing.T) {
			response := do(t, f.api, http.MethodGet, path, "")
			if response.Code != http.StatusOK {
				t.Fatalf("%d: %s", response.Code, response.Body.String())
			}
			data := decodeAny(t, response)
			if list, ok := data.([]any); ok {
				if len(list) != 1 {
					t.Fatalf("expected one record: %#v", list)
				}
				data = list[0]
			}
			record := data.(map[string]any)
			actions, ok := record["actions"].(map[string]any)
			if !ok || len(actions) == 0 || record["mcpId"] != "svc-1" {
				t.Fatalf("missing record or actions: %#v", record)
			}
			for name, value := range actions {
				action := value.(map[string]any)
				if action["allowed"] == false && action["reason"] == nil {
					t.Errorf("%s lacks a reason: %#v", name, action)
				}
			}
		})
	}
	response := do(t, f.api, http.MethodPost, "/api/pipelines/pipe-1/retry", "")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"actions"`) {
		t.Fatalf("mutation lost projection: %d %s", response.Code, response.Body.String())
	}
	for _, file := range []string{"builds.json", "deployments.json", "pipelines.json"} {
		data, err := os.ReadFile(filepath.Join(f.dir, file))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), `"actions"`) {
			t.Fatalf("request-scoped actions persisted in %s", file)
		}
	}
}

func TestActionsRespectAccountScopeAndCapabilities(t *testing.T) {
	f := newAPIFixture(t, false)
	f.api.accounts = &accounts.Service{}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r = r.WithContext(context.WithValue(r.Context(), accountContextKey{}, &accounts.Account{Role: accounts.RoleProject, MCPIDs: []string{"svc-1"}}))
	job := testfixture.BuildJob()
	if !f.api.buildView(r, job).Actions.Deploy.Allowed {
		t.Fatal("assigned project operator lost existing API permission")
	}
	job.McpID = "other-project"
	if action := f.api.buildView(r, job).Actions.Deploy; action.Allowed || action.Reason != "mcp_not_assigned" {
		t.Fatalf("cross-project action: %+v", action)
	}
	if list := f.api.buildViews(r, []contracts.BuildJob{job}); len(list) != 0 {
		t.Fatal("foreign job included")
	}
	job = testfixture.BuildJob()
	f.configure(func(options *control.Options) { options.Hosting.Capabilities.Deployments = false })
	if action := f.api.buildView(r, job).Actions.Deploy; action.Allowed || action.Reason != "capability_unavailable" {
		t.Fatalf("disabled capability: %+v", action)
	}
}

func TestRollbackActionsRespectSecretBindings(t *testing.T) {
	f := newAPIFixture(t, false)
	f.api.accounts = &accounts.Service{}
	deployment := testfixture.Deployment()
	deployment.PreviousRevision = &contracts.DeploymentRevision{
		RepoID: deployment.RepoID, McpID: deployment.McpID, Image: "mcp:v1", Runtime: &contracts.McpRuntimeSpec{},
		EnvOverrides: contracts.DeploymentEnvOverrides{"TOKEN": {Kind: "secret", SecretRef: "env:OLD_TOKEN"}},
	}
	for _, role := range []accounts.Role{accounts.RoleProject, accounts.RoleAdmin} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r = r.WithContext(context.WithValue(r.Context(), accountContextKey{}, &accounts.Account{Role: role, MCPIDs: []string{"svc-1"}}))
		action := f.api.deploymentView(r, deployment).Actions.Rollback
		if action.Allowed != (role == accounts.RoleAdmin) {
			t.Errorf("%s: %+v", role, action)
		}
		data, err := json.Marshal(deployment)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), `"actions"`) {
			t.Fatal("view changed persisted record type")
		}
	}
}
