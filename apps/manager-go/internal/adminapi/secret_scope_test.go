package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/accounts"
	"github.com/mcp-platform/manager/internal/control"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/pipeline"
	"github.com/mcp-platform/manager/internal/runtime"
	"github.com/mcp-platform/manager/internal/testfixture"
)

func scopedSecretRequest(api *API, role accounts.Role, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	account := &accounts.Account{ID: "test-operator", Role: role, Enabled: true, MCPIDs: []string{"demo", "local-1", "svc-1"}}
	r = r.WithContext(context.WithValue(r.Context(), accountContextKey{}, account))
	w := httptest.NewRecorder()
	api.route.ServeHTTP(w, r)
	return w
}

func TestProjectSecretReferencesRejectedBeforeSideEffects(t *testing.T) {
	f := newAPIFixture(t, true)
	f.api.accounts = &accounts.Service{}
	store := database.NewFileConfigStore(filepath.Join(t.TempDir(), "config.json"))
	if _, err := store.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.configure(func(options *control.Options) { options.Config = store })
	cases := []struct{ method, path, body string }{
		{"PUT", "/api/servers/demo", `{"displayName":"Demo","transport":"http","url":"http://untrusted/mcp","enabled":true,"expose":true,"authentication":{"type":"bearer","secretRef":"env:PLATFORM_TOKEN"}}`},
		{"PUT", "/api/servers/demo/authentication", `{"type":"api-key","header":"X-API-Key","secretRef":"file:/private/other-project"}`},
		{"POST", "/api/deployments", `{"repoId":"repo-1","mcpId":"svc-1","tag":"latest","id":"dep-1","envOverrides":{"TOKEN":{"kind":"secret","secretRef":"env:PLATFORM_TOKEN"}}}`},
		{"POST", "/api/pipelines", `{"repoId":"repo-1","mcpId":"svc-1","id":"dep-1","envOverrides":{"TOKEN":{"kind":"secret","secretRef":"env:PLATFORM_TOKEN"}}}`},
		{"PUT", "/api/servers/local-1/local-runtime-config", `{"envOverrides":{"TOKEN":{"kind":"secret","secretRef":"env:PLATFORM_TOKEN"}}}`},
	}
	for _, c := range cases {
		t.Run(c.path, func(t *testing.T) {
			before := len(f.gateway.Calls())
			w := scopedSecretRequest(f.api, accounts.RoleProject, c.method, c.path, c.body)
			if w.Code != http.StatusForbidden {
				t.Fatalf("got %d: %s", w.Code, w.Body.String())
			}
			if len(f.gateway.Calls()) != before {
				t.Fatal("rejected reference reached downstream")
			}
		})
	}
	if len(store.Get().DownstreamAuth) != 0 || len(store.Get().MCPServers) != 0 {
		t.Fatal("rejected references persisted")
	}
}

func TestProjectCannotRetargetApprovedAuthentication(t *testing.T) {
	for _, overlay := range []bool{false, true} {
		t.Run(map[bool]string{false: "inline", true: "overlay"}[overlay], func(t *testing.T) {
			f := newAPIFixture(t, false)
			f.api.accounts = &accounts.Service{}
			store := database.NewFileConfigStore(filepath.Join(t.TempDir(), "config.json"))
			if _, err := store.Load(context.Background()); err != nil {
				t.Fatal(err)
			}
			f.configure(func(options *control.Options) { options.Config = store })
			auth := &contracts.DownstreamAuthentication{Type: "bearer", SecretRef: "env:APPROVED_DEMO"}
			cfg := contracts.McpServerConfig{DisplayName: "Demo", Transport: "http", URL: "http://demo.internal/mcp", Enabled: true, Expose: true}
			if !overlay {
				cfg.Authentication = auth
			}
			if err := store.SetServer(context.Background(), "demo", cfg); err != nil {
				t.Fatal(err)
			}
			if overlay {
				if err := store.SetDownstreamAuth(context.Background(), "demo", auth); err != nil {
					t.Fatal(err)
				}
			}
			cfg.URL = "http://untrusted/mcp"
			data, _ := json.Marshal(cfg)
			w := scopedSecretRequest(f.api, accounts.RoleProject, "PUT", "/api/servers/demo", string(data))
			if w.Code != 403 {
				t.Fatalf("retarget got %d: %s", w.Code, w.Body.String())
			}
			if store.Get().MCPServers["demo"].URL != "http://demo.internal/mcp" {
				t.Fatal("retarget persisted")
			}
			cfg.URL = "http://demo.internal/mcp"
			cfg.DisplayName = "Renamed"
			data, _ = json.Marshal(cfg)
			w = scopedSecretRequest(f.api, accounts.RoleProject, "PUT", "/api/servers/demo", string(data))
			if w.Code != 200 {
				t.Fatalf("same binding edit got %d: %s", w.Code, w.Body.String())
			}
			w = scopedSecretRequest(f.api, accounts.RoleAdmin, "PUT", "/api/servers/demo/authentication", `{"type":"bearer","secretRef":"file:/run/secrets/new-approved"}`)
			if w.Code != 200 {
				t.Fatalf("admin legacy reference got %d: %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestProjectEnvironmentBindingsRemainServiceAndNameScoped(t *testing.T) {
	api := &API{accounts: &accounts.Service{}}
	r := httptest.NewRequest("PUT", "/", nil).WithContext(context.WithValue(context.Background(), accountContextKey{}, &accounts.Account{Role: accounts.RoleProject}))
	approved := contracts.DeploymentEnvOverrides{"TOKEN": {Kind: "secret", SecretRef: "env:PROJECT_TOKEN"}}
	if !api.allowEnvSecrets(r, approved, approved) {
		t.Fatal("approved binding reuse rejected")
	}
	if api.allowEnvSecrets(r, contracts.DeploymentEnvOverrides{"OTHER": approved["TOKEN"]}, approved) {
		t.Fatal("binding copied into another variable")
	}
	if api.allowEnvSecrets(r, approved, nil) {
		t.Fatal("another service inherited binding")
	}
	if !api.allowEnvSecrets(r, contracts.DeploymentEnvOverrides{"TOKEN": {Kind: "literal", Value: "project-value"}}, approved) {
		t.Fatal("literal project setting rejected")
	}
}

func TestPipelineRetryRevalidatesTargetAndHistoricalSecrets(t *testing.T) {
	for _, foreign := range []bool{false, true} {
		t.Run(map[bool]string{false: "removed secret", true: "reused target"}[foreign], func(t *testing.T) {
			f := newAPIFixture(t, false)
			f.api.accounts = &accounts.Service{}
			manager := f.plane.Pipelines()
			if _, err := f.pipelineStore.Load(context.Background()); err != nil {
				t.Fatal(err)
			}
			mcp := "svc-1"
			if foreign {
				mcp = "demo"
			}
			_, err := f.pipelineStore.Mutate(context.Background(), func(doc *pipeline.PipelinesDocument) error {
				p := doc.Pipelines["pipe-1"]
				p.McpID = mcp
				p.DeployID = "dep-1"
				p.RepoID = "repo-1"
				p.Phase = contracts.PipelineFailed
				if !foreign {
					p.EnvOverrides = contracts.DeploymentEnvOverrides{"TOKEN": {Kind: "secret", SecretRef: "env:REVOKED"}}
				}
				doc.Pipelines["pipe-1"] = p
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest("POST", "/api/pipelines/pipe-1/retry", nil)
			r = r.WithContext(context.WithValue(r.Context(), accountContextKey{}, &accounts.Account{Role: accounts.RoleProject, MCPIDs: []string{mcp}}))
			w := httptest.NewRecorder()
			f.api.route.ServeHTTP(w, r)
			if w.Code != http.StatusForbidden {
				t.Fatalf("retry got%d %s", w.Code, w.Body.String())
			}
			items, err := manager.List(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(items) != 1 {
				t.Fatal("rejected retry queued a new pipeline")
			}
		})
	}
}

func TestCrossServiceRevisionIsPrivateAcrossHTTPViews(t *testing.T) {
	f := newAPIFixture(t, false)
	f.api.accounts = &accounts.Service{}
	record := testfixture.Deployment()
	record.PreviousImage = "private-project-a:old"
	record.PreviousRevision = &contracts.DeploymentRevision{RepoID: "private-project-a", McpID: "other-service", Image: record.PreviousImage, EnvOverrides: contracts.DeploymentEnvOverrides{"TOKEN": {Kind: "secret", SecretRef: "env:OTHER_PROJECT"}}}
	path := filepath.Join(t.TempDir(), "deployments.json")
	testfixture.WriteDocument(t, path, runtime.DeploymentsDocument{Version: 1, Deployments: map[string]contracts.Deployment{record.ID: record}})
	f.configure(func(options *control.Options) {
		options.Deployments = runtime.NewDeploymentManager(runtime.DeploymentManagerOptions{Store: database.NewFileDocStore(path, runtime.CreateDefaultDeployments, runtime.NormalizeDeploymentsDocument), Driver: fakeDriver{}, Catalog: testfixture.Catalog{}, LogDirectory: t.TempDir()})
	})
	for _, path := range []string{"/api/deployments/dep-1", "/api/deployments", "/api/deployments?repoId=repo-1&limit=1", "/api/deployments?repoId=repo-1&mcpId=svc-1&current=true"} {
		w := scopedSecretRequest(f.api, accounts.RoleProject, "GET", path, "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), "dep-1") {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		for _, private := range []string{"private-project-a", "OTHER_PROJECT", "other-service"} {
			if strings.Contains(w.Body.String(), private) {
				t.Fatalf("%s exposed %s", path, private)
			}
		}
	}
}

func TestProjectRollbackCannotReviveRemovedSecretBinding(t *testing.T) {
	f := newAPIFixture(t, false)
	f.api.accounts = &accounts.Service{}
	record := testfixture.Deployment()
	record.PreviousRevision = &contracts.DeploymentRevision{RepoID: record.RepoID, McpID: record.McpID, Image: record.PreviousImage, EnvOverrides: contracts.DeploymentEnvOverrides{"TOKEN": {Kind: "secret", SecretRef: "env:REVOKED"}}}
	path := filepath.Join(t.TempDir(), "deployments.json")
	testfixture.WriteDocument(t, path, runtime.DeploymentsDocument{Version: 1, Deployments: map[string]contracts.Deployment{record.ID: record}})
	f.configure(func(options *control.Options) {
		options.Deployments = runtime.NewDeploymentManager(runtime.DeploymentManagerOptions{Store: database.NewFileDocStore(path, runtime.CreateDefaultDeployments, runtime.NormalizeDeploymentsDocument), Driver: fakeDriver{}, Catalog: testfixture.Catalog{}, LogDirectory: t.TempDir()})
	})
	w := scopedSecretRequest(f.api, accounts.RoleProject, "POST", "/api/deployments/dep-1/rollback", "")
	if w.Code != 403 {
		t.Fatalf("rollback: %d %s", w.Code, w.Body.String())
	}
}
