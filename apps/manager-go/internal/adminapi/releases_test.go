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
	"github.com/mcp-platform/manager/internal/authorization"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/control"
	"github.com/mcp-platform/manager/internal/deploy"
	"github.com/mcp-platform/manager/internal/market"
	"github.com/mcp-platform/manager/internal/release"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
	"github.com/mcp-platform/manager/internal/testfixture"
)

func releaseAPIFixture(t *testing.T, warning bool) (*apiFixture, string, *docstore.Store[build.Document]) {
	t.Helper()
	f := newAPIFixture(t, false)
	commit, digest := strings.Repeat("a", 40), "sha256:"+strings.Repeat("b", 64)
	manifest := &contracts.CatalogMcp{RepoID: "repo-1", ID: "svc-1", Commit: commit, ImageRepository: "registry.test/mcp/svc", Runtime: contracts.McpRuntimeSpec{Port: 8080, Env: map[string]string{"PRIVATE": "frozen-env-secret"}}, Build: contracts.McpBuildSpec{BuildArgs: map[string]string{"TOKEN": "frozen-build-secret"}}, Metadata: &contracts.MCPMetadata{Description: "Release fixture"}}
	job := contracts.BuildJob{ID: "release-build", RepoID: "repo-1", McpID: "svc-1", Commit: commit, Digest: digest, Tag: "build-one", ImageRepository: manifest.ImageRepository, Manifest: manifest, Phase: contracts.BuildDone, Checks: []contracts.BuildCheck{{ID: "source", Status: "passed"}, {ID: "configuration", Status: "passed"}, {ID: "image", Status: "passed"}}}
	if warning {
		job.Checks = append(job.Checks, contracts.BuildCheck{ID: "optional-warning", Status: "warning", Detail: "first warning"})
	}
	buildStore := docstore.NewFile(filepath.Join(f.dir, "release-builds.json"), func() build.Document {
		return build.Document{Version: 1, Jobs: map[string]contracts.BuildJob{job.ID: job}}
	}, build.NormalizeDocument)
	builds := build.New(build.Options{Store: buildStore})
	instance := contracts.Deployment{ID: "release-instance", RepoID: job.RepoID, McpID: job.McpID, Image: job.ImageRepository + ":" + job.Tag, Digest: job.Digest, ManifestCommit: commit, Runtime: &manifest.Runtime, State: contracts.DeploymentHealthy, InternalURL: "http://release-runtime/mcp", ContainerID: "release-container"}
	manager := deploy.New(deploy.Options{Store: docstore.NewFile(filepath.Join(f.dir, "release-deployments.json"), func() deploy.Document {
		return deploy.Document{Version: 1, Deployments: map[string]contracts.Deployment{instance.ID: instance}}
	}, deploy.NormalizeDocument), Driver: fakeDriver{}, Catalog: testfixture.Catalog{}, LogDirectory: filepath.Join(f.dir, "release-logs")})
	versions := release.New(docstore.NewFile(filepath.Join(f.dir, "release-versions.json"), release.CreateDefault, release.NormalizeDocument))
	f.configure(func(options *control.Options) {
		options.Builds = builds
		options.Deployments = manager
		options.Releases = versions
	})
	for _, config := range control.DeploymentServerConfigs(&instance) {
		if _, err := f.registry.Reload(t.Context(), config.ID, config.Config); err != nil {
			t.Fatal(err)
		}
	}
	return f, market.Key("repository", job.RepoID, job.McpID), buildStore
}

func checkRelease(t *testing.T, f *apiFixture, key string) contracts.MarketReleaseCandidate {
	t.Helper()
	response := do(t, f.api, http.MethodPost, "/api/marketplace/"+key+"/release-check", `{"deploymentId":"release-instance"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("check %d: %s", response.Code, response.Body.String())
	}
	var candidate contracts.MarketReleaseCandidate
	if err := json.Unmarshal(response.Body.Bytes(), &candidate); err != nil {
		t.Fatal(err)
	}
	return candidate
}

func publishRelease(t *testing.T, f *apiFixture, key string, candidate contracts.MarketReleaseCandidate, acknowledge bool) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]any{"deploymentId": candidate.DeploymentID, "version": "1.0.0", "fingerprint": candidate.Fingerprint, "acknowledgeWarnings": acknowledge})
	if err != nil {
		t.Fatal(err)
	}
	return do(t, f.api, http.MethodPost, "/api/marketplace/"+key+"/releases", string(body))
}

func TestMarketReleasePublishHistoryAndWithdrawalDoNotChangeInstances(t *testing.T) {
	f, key, _ := releaseAPIFixture(t, false)
	before, err := f.plane.Deployments().Get(t.Context(), "release-instance")
	if err != nil {
		t.Fatal(err)
	}
	candidate := checkRelease(t, f, key)
	if candidate.Quality.Status != "passed" {
		t.Fatalf("quality: %+v", candidate.Quality)
	}
	rpcCount := len(f.gateway.Calls())
	response := publishRelease(t, f, key, candidate, false)
	if response.Code != http.StatusCreated {
		t.Fatalf("publish %d: %s", response.Code, response.Body.String())
	}
	if len(f.gateway.Calls()) <= rpcCount {
		t.Fatal("publish reused a preview instead of fresh checks")
	}
	var published contracts.MarketRelease
	if err := json.Unmarshal(response.Body.Bytes(), &published); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"frozen-env-secret", "frozen-build-secret", "manifest", "envOverrides"} {
		if strings.Contains(response.Body.String(), secret) {
			t.Fatalf("private %q in public release", secret)
		}
	}
	after, _ := f.plane.Deployments().Get(t.Context(), "release-instance")
	if before.Digest != after.Digest || before.ContainerID != after.ContainerID {
		t.Fatal("publishing changed the running instance")
	}
	if duplicate := publishRelease(t, f, key, candidate, false); duplicate.Code != http.StatusConflict {
		t.Fatalf("duplicate version %d", duplicate.Code)
	}
	withdraw := do(t, f.api, http.MethodPost, "/api/marketplace/"+key+"/releases/"+published.ID+"/withdraw", `{"expectedRevision":1,"reason":"superseded"}`)
	if withdraw.Code != http.StatusOK {
		t.Fatalf("withdraw %d: %s", withdraw.Code, withdraw.Body.String())
	}
	if stale := do(t, f.api, http.MethodPost, "/api/marketplace/"+key+"/releases/"+published.ID+"/withdraw", `{"expectedRevision":1,"reason":"another change"}`); stale.Code != http.StatusConflict {
		t.Fatalf("stale withdrawal %d", stale.Code)
	}
	after, _ = f.plane.Deployments().Get(t.Context(), "release-instance")
	if after.State != contracts.DeploymentHealthy || before.ContainerID != after.ContainerID {
		t.Fatal("withdrawal stopped the existing instance")
	}
	f.configure(func(options *control.Options) { options.Catalog = nil; options.Builds = nil; options.Deployments = nil })
	history := do(t, f.api, http.MethodGet, "/api/marketplace/"+key+"/releases", "")
	var page contracts.MarketReleaseList
	if err := json.Unmarshal(history.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || page.Items[0].Status != contracts.MarketReleaseWithdrawn {
		t.Fatalf("history disappeared: %s", history.Body.String())
	}
	directory := do(t, f.api, http.MethodGet, "/api/marketplace?source=release", "")
	var listings contracts.MarketList
	if err := json.Unmarshal(directory.Body.Bytes(), &listings); err != nil {
		t.Fatal(err)
	}
	if len(listings.Items) != 1 || listings.Items[0].ID != key {
		t.Fatalf("release-only directory disappeared: %s", directory.Body.String())
	}
}

func TestMarketReleaseWarningsMustBeAcknowledgedAndCannotChange(t *testing.T) {
	f, key, store := releaseAPIFixture(t, true)
	candidate := checkRelease(t, f, key)
	if candidate.Quality.Status != "warning" {
		t.Fatalf("warning not shown: %+v", candidate.Quality)
	}
	if response := publishRelease(t, f, key, candidate, false); response.Code != http.StatusConflict {
		t.Fatalf("warning accepted without acknowledgement: %d", response.Code)
	}
	if _, err := store.Mutate(t.Context(), func(document *build.Document) error {
		job := document.Jobs["release-build"]
		job.Checks[3].Detail = "a new warning"
		document.Jobs[job.ID] = job
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if response := publishRelease(t, f, key, candidate, true); response.Code != http.StatusConflict {
		t.Fatalf("new warning reused old confirmation: %d", response.Code)
	}
	fresh := checkRelease(t, f, key)
	if response := publishRelease(t, f, key, fresh, true); response.Code != http.StatusCreated {
		t.Fatalf("acknowledged fresh warning rejected %d: %s", response.Code, response.Body.String())
	}
}

func TestMarketReleaseDeploymentUsesFrozenArtifactAndRejectsWithdrawal(t *testing.T) {
	f, key, _ := releaseAPIFixture(t, false)
	response := publishRelease(t, f, key, checkRelease(t, f, key), false)
	if response.Code != http.StatusCreated {
		t.Fatalf("publish %d: %s", response.Code, response.Body.String())
	}
	var published contracts.MarketRelease
	if err := json.Unmarshal(response.Body.Bytes(), &published); err != nil {
		t.Fatal(err)
	}
	f.configure(func(options *control.Options) { options.Builds = nil; options.Catalog = nil })
	body := `{"repoId":"repo-1","mcpId":"svc-1","releaseId":"` + published.ID + `","id":"release-install"}`
	installed := do(t, f.api, http.MethodPost, "/api/deployments", body)
	if installed.Code != http.StatusOK {
		t.Fatalf("frozen install %d: %s", installed.Code, installed.Body.String())
	}
	record, err := f.plane.Deployments().Get(t.Context(), "release-install")
	if err != nil || record == nil || record.ReleaseID != published.ID || record.Digest != published.Digest || record.ManifestCommit != published.Commit || record.Runtime.Env["PRIVATE"] != "frozen-env-secret" {
		t.Fatalf("frozen artifact not deployed: %+v %v", record, err)
	}
	for name, response := range map[string]*httptest.ResponseRecorder{
		"deploy": installed,
		"get":    do(t, f.api, http.MethodGet, "/api/deployments/release-install", ""),
	} {
		var view contracts.Deployment
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &view) != nil || view.ReleaseID != published.ID {
			t.Fatalf("%s response lost release provenance: %d %s", name, response.Code, response.Body.String())
		}
	}
	if mixed := do(t, f.api, http.MethodPost, "/api/deployments", strings.TrimSuffix(body, "}")+`,"tag":"other"}`); mixed.Code != http.StatusBadRequest {
		t.Fatalf("mixed release/tag accepted: %d", mixed.Code)
	}
	if wrong := do(t, f.api, http.MethodPost, "/api/deployments", strings.ReplaceAll(body, `"repo-1"`, `"other-repo"`)); wrong.Code != http.StatusNotFound {
		t.Fatalf("cross source release accepted: %d", wrong.Code)
	}
	withdraw := do(t, f.api, http.MethodPost, "/api/marketplace/"+key+"/releases/"+published.ID+"/withdraw", `{"expectedRevision":1,"reason":"withdraw"}`)
	if withdraw.Code != 200 {
		t.Fatalf("withdraw %d", withdraw.Code)
	}
	if blocked := do(t, f.api, http.MethodPost, "/api/deployments", body); blocked.Code != http.StatusConflict {
		t.Fatalf("withdrawn release installed: %d", blocked.Code)
	}
}

func TestMarketReleaseRoutesRejectModelManagementScope(t *testing.T) {
	f, key, _ := releaseAPIFixture(t, false)
	for _, route := range []struct{ method, path, body string }{{http.MethodGet, "/releases", ""}, {http.MethodPost, "/release-check", `{"deploymentId":"release-instance"}`}, {http.MethodPost, "/releases", `{}`}, {http.MethodPost, "/releases/unknown/withdraw", `{}`}} {
		request := httptest.NewRequest(route.method, "/api/marketplace/"+key+route.path, strings.NewReader(route.body))
		request = request.WithContext(withManagementGrant(context.Background(), managementTestGrant([]string{"svc-1"}, authorization.PermissionDeploy, authorization.PermissionPublish)))
		response := httptest.NewRecorder()
		f.api.Handler().ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Fatalf("model accessed %s: %d", route.path, response.Code)
		}
	}
}

func TestMarketReleaseInputErrorsDoNotRunSDKChecks(t *testing.T) {
	f, key, _ := releaseAPIFixture(t, false)
	before := len(f.gateway.Calls())
	response := do(t, f.api, http.MethodPost, "/api/marketplace/"+key+"/releases", `{"deploymentId":"release-instance","version":"bad/version","fingerprint":"`+strings.Repeat("0", 64)+`"}`)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "version") {
		t.Fatalf("invalid version lacks useful feedback: %d %s", response.Code, response.Body.String())
	}
	if len(f.gateway.Calls()) != before {
		t.Fatal("invalid form ran expensive SDK checks")
	}
}

func TestMarketReleaseRecoveryGatesWritesButPreservesHistoryReads(t *testing.T) {
	versions := release.New(docstore.NewFile(filepath.Join(t.TempDir(), "release-versions.json"), release.CreateDefault, release.NormalizeDocument))
	plane := control.New(control.Options{Releases: versions})
	if err := plane.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	api := New(Options{Plane: plane})
	key := market.Key("repository", "repo", "svc")
	for _, path := range []string{"/release-check", "/releases", "/releases/unknown/withdraw"} {
		response := do(t, api, http.MethodPost, "/api/marketplace/"+key+path, `{}`)
		if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "runtime recovery") {
			t.Fatalf("startup admitted mutation: %s %d %s", path, response.Code, response.Body.String())
		}
	}
	if history := do(t, api, http.MethodGet, "/api/marketplace/"+key+"/releases", ""); history.Code != http.StatusOK {
		t.Fatalf("history unavailable during startup: %d %s", history.Code, history.Body.String())
	}
}
