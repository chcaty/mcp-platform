package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/authorization"
	"github.com/mcp-platform/manager/internal/control"
	"github.com/mcp-platform/manager/internal/deploy"
	"github.com/mcp-platform/manager/internal/market"
	mcpregistry "github.com/mcp-platform/manager/internal/mcp/registry"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	"github.com/mcp-platform/manager/internal/servicecatalog"
	sourcecatalog "github.com/mcp-platform/manager/internal/source/catalog"
	configstore "github.com/mcp-platform/manager/internal/storage/config"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
	"github.com/mcp-platform/manager/internal/testfixture"
)

func TestMarketplaceIncludesUnbuiltSourcesAndKeepsConflictsSeparate(t *testing.T) {
	f := newAPIFixture(t, true)
	const currentCommit = "1111111111111111111111111111111111111111"
	entries := map[string]sourcecatalog.Entry{}
	repos := map[string]contracts.RepositorySpec{}
	for _, repoID := range []string{"repo-a", "repo-b"} {
		spec := contracts.RepositorySpec{ID: repoID, URL: "https://user:repo-password@example.test/repo.git", Enabled: true}
		repos[repoID] = spec
		entries[repoID] = sourcecatalog.Entry{Spec: spec, Mcps: map[string]contracts.CatalogMcp{"demo": {RepoID: repoID, ID: "demo", DisplayName: "Invoices", Commit: currentCommit, Subdir: "invoice", Metadata: &contracts.MCPMetadata{Description: "Read invoices", Categories: []string{"Finance"}}, Runtime: contracts.McpRuntimeSpec{Env: map[string]string{"PASSWORD": "runtime-secret"}}, Build: contracts.McpBuildSpec{BuildArgs: map[string]string{"TOKEN": "build-secret"}}}}}
	}
	catalog := sourcecatalog.New(sourcecatalog.Options{Root: filepath.Join(f.dir, "repos"), Store: docstore.NewFile(filepath.Join(f.dir, "market-catalog.json"), func() sourcecatalog.Document {
		return sourcecatalog.Document{Version: 1, Repositories: repos, Checkouts: entries}
	}, sourcecatalog.NormalizeDocument)})
	config := configstore.NewFile(filepath.Join(f.dir, "market-config.json"))
	testfixture.WriteDocument(t, filepath.Join(f.dir, "market-config.json"), contracts.PlatformConfig{MCPServers: map[string]contracts.McpServerConfig{"demo": {Transport: "http", URL: "https://user:password@demo.internal/mcp", Headers: map[string]string{"Authorization": "Bearer private-token"}, Enabled: true, Metadata: &contracts.MCPMetadata{Description: "External invoices"}}}})
	if _, err := config.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.configure(func(options *control.Options) { options.Catalog = catalog; options.Config = config })
	response := do(t, f.api, http.MethodGet, "/api/marketplace?q=invoices&limit=1", "")
	if response.Code != http.StatusOK {
		t.Fatalf("status %d: %s", response.Code, response.Body.String())
	}
	var page contracts.MarketList
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 || len(page.Items) != 1 {
		t.Fatalf("wrong filtered directory: %+v", page)
	}
	all := do(t, f.api, http.MethodGet, "/api/marketplace", "")
	for _, secret := range []string{"repo-password", "runtime-secret", "build-secret", "private-token", "https://user:", f.dir} {
		if strings.Contains(all.Body.String(), secret) {
			t.Fatalf("private source detail %q leaked", secret)
		}
	}
	key := market.Key("repository", "repo-a", "demo")
	detail := do(t, f.api, http.MethodGet, "/api/marketplace/"+key, "")
	var item contracts.MarketEntry
	if err := json.Unmarshal(detail.Body.Bytes(), &item); err != nil {
		t.Fatal(err)
	}
	if detail.Code != http.StatusOK || item.McpID != "demo" || item.Metadata.Description != "Read invoices" || len(item.Conflicts) == 0 || len(item.ServiceIDs) != 0 {
		t.Fatalf("invalid conflicting detail: %s", detail.Body.String())
	}
	if item.Origins[0].Commit != currentCommit {
		t.Fatal("current source commit lost")
	}
}

func TestMarketplaceReleaseRoutesAreRemoved(t *testing.T) {
	f := newAPIFixture(t, false)
	entry := "/api/marketplace/" + market.Key("repository", "repo-1", "svc-1")
	for _, route := range []struct{ method, suffix string }{
		{http.MethodGet, "/releases"}, {http.MethodPost, "/releases"},
		{http.MethodPost, "/release-check"}, {http.MethodPost, "/releases/old/withdraw"},
	} {
		response := do(t, f.api, route.method, entry+route.suffix, "{}")
		if response.Code != http.StatusNotFound {
			t.Errorf("%s %s returned %d", route.method, route.suffix, response.Code)
		}
	}
}

func TestMarketplaceStoppedInstanceKeepsDiagnosticRoute(t *testing.T) {
	dir := t.TempDir()
	deployment := contracts.Deployment{ID: "stopped-instance", RepoID: "repo", McpID: "invoice", State: contracts.DeploymentStopped}
	manager := deploy.New(deploy.Options{Store: docstore.NewFile(filepath.Join(dir, "deployments.json"), func() deploy.Document {
		return deploy.Document{Version: 1, Deployments: map[string]contracts.Deployment{deployment.ID: deployment}}
	}, deploy.NormalizeDocument)})
	catalog := servicecatalog.New(docstore.NewFile(filepath.Join(dir, "service-catalog.json"), servicecatalog.CreateDefault, servicecatalog.NormalizeDocument))
	if err := catalog.Reconcile(t.Context(), []servicecatalog.Candidate{{ID: deployment.ID, Origins: []contracts.McpServiceOrigin{{Type: "deployment", DeploymentID: deployment.ID, RepoID: "repo", McpID: "invoice"}}, ObservedState: contracts.ObservedStopped}}); err != nil {
		t.Fatal(err)
	}
	api := New(Options{Plane: control.New(control.Options{Deployments: manager, ServiceCatalog: catalog})})
	response := do(t, api, http.MethodGet, "/api/marketplace", "")
	var page contracts.MarketList
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].ObservedState != "stopped" || len(page.Items[0].Conflicts) != 0 || len(page.Items[0].ServiceIDs) != 1 || len(page.Items[0].Instances[0].ServiceIDs) != 1 {
		t.Fatalf("stopped instance lost diagnostic ownership: %s", response.Body.String())
	}
}

func TestMarketplaceFailedLocalSourceKeepsDiagnosticRoute(t *testing.T) {
	f := newAPIFixture(t, true)
	source := f.plane.LocalSources().Sources()["local-1"]
	if err := f.registry.Remove(t.Context(), "local-1"); err != nil {
		t.Fatal(err)
	}
	if err := f.plane.ServiceCatalog().Reconcile(t.Context(), []servicecatalog.Candidate{{ID: "local-1", Origins: []contracts.McpServiceOrigin{{Type: "local", Directory: source.Directory}}, ObservedState: contracts.ObservedError, Error: "/private/secret-path failed"}}); err != nil {
		t.Fatal(err)
	}
	response := do(t, f.api, http.MethodGet, "/api/marketplace?source=local", "")
	var page contracts.MarketList
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].ObservedState != "error" || len(page.Items[0].Conflicts) != 0 || len(page.Items[0].ServiceIDs) != 1 {
		t.Fatalf("local failure lost diagnostics: %s", response.Body.String())
	}
	if strings.Contains(response.Body.String(), "secret-path") {
		t.Fatal("runtime error path escaped the directory projection")
	}
}

func TestMarketplaceNewFailedTargetDoesNotInheritCachedCapabilities(t *testing.T) {
	dir := t.TempDir()
	failingGateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer failingGateway.Close()
	registry := mcpregistry.New(mcpregistry.Options{GatewayBaseURL: failingGateway.URL, ReconnectBackoff: []time.Duration{time.Hour}})
	defer func() {
		if err := registry.CloseAll(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	config := configstore.NewFile(filepath.Join(dir, "config.json"))
	newTarget := contracts.McpServerConfig{DisplayName: "New target", Transport: "http", URL: "http://new-target/mcp", Enabled: true}
	testfixture.WriteDocument(t, filepath.Join(dir, "config.json"), contracts.PlatformConfig{MCPServers: map[string]contracts.McpServerConfig{"same": newTarget}})
	if _, err := config.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	snapshot, err := registry.Reload(ctx, "same", newTarget)
	if err != nil || snapshot == nil || snapshot.Status != mcpstate.ServerError {
		t.Fatalf("expected a failed target snapshot: %+v %v", snapshot, err)
	}
	catalog := servicecatalog.New(docstore.NewFile(filepath.Join(dir, "service-catalog.json"), servicecatalog.CreateDefault, servicecatalog.NormalizeDocument))
	if err := catalog.Reconcile(t.Context(), []servicecatalog.Candidate{{ID: "same", Origins: []contracts.McpServiceOrigin{{Type: "external", Transport: "http", Target: "http://old-target/mcp"}}, ObservedState: contracts.ObservedConnected, Capabilities: &contracts.McpCapabilitySnapshot{Tools: []any{"old-only-tool"}}}}); err != nil {
		t.Fatal(err)
	}
	api := New(Options{Plane: control.New(control.Options{Config: config, Registry: registry, ServiceCatalog: catalog})})
	response := do(t, api, http.MethodGet, "/api/marketplace", "")
	var page contracts.MarketList
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].ObservedState != "error" || page.Items[0].Capabilities.Known || page.Items[0].Capabilities.Tools != 0 {
		t.Fatalf("old target capabilities inherited: %s", response.Body.String())
	}
}

func TestMarketplaceReadRoutesValidateAndRejectModelScope(t *testing.T) {
	f := newAPIFixture(t, true)
	for _, path := range []string{"/api/marketplace?limit=0", "/api/marketplace?source=bogus", "/api/marketplace?source=release"} {
		if response := do(t, f.api, http.MethodGet, path, ""); response.Code != 400 {
			t.Fatalf("%s: %d", path, response.Code)
		}
	}
	if response := do(t, f.api, http.MethodGet, "/api/marketplace/no-such-key", ""); response.Code != 404 {
		t.Fatalf("unknown detail: %d", response.Code)
	}
	if response := do(t, f.api, http.MethodPost, "/api/marketplace", ""); response.Code != 405 || response.Header().Get("Allow") != "GET" {
		t.Fatalf("wrong method: %d", response.Code)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/marketplace", nil)
	request = request.WithContext(withManagementGrant(request.Context(), &authorization.Grant{Record: authorization.Record{MCPIDs: []string{"local-1"}}}))
	response := httptest.NewRecorder()
	f.api.Handler().ServeHTTP(response, request)
	if response.Code != 403 {
		t.Fatalf("model scope gained Console catalog access: %d", response.Code)
	}
	pageResponse := do(t, f.api, http.MethodGet, "/api/marketplace?source=local", "")
	var page contracts.MarketList
	if err := json.Unmarshal(pageResponse.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].McpID != "local-1" || len(page.Items[0].Instances) != 0 {
		t.Fatalf("local source missing or fake install: %+v", page)
	}
}
