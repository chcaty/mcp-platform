package adminapi

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/control"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

func setDeploymentTestBuilds(fixture *apiFixture, jobs map[string]contracts.BuildJob) {
	fixture.configure(func(options *control.Options) {
		options.Builds = build.New(build.Options{Store: docstore.NewFile("", func() build.Document {
			return build.Document{Version: 1, Jobs: jobs}
		}, build.NormalizeDocument)})
	})
}

func TestDeployExistingTagUsesBuildManifestAndDigest(t *testing.T) {
	fixture := newAPIFixture(t, false)
	digest := "sha256:" + strings.Repeat("a", 64)
	manifest := &contracts.CatalogMcp{
		RepoID: "repo-1", ID: "svc-1", Commit: "old-commit", ImageRepository: "registry.example.test/old/svc-1",
		Runtime: contracts.McpRuntimeSpec{Port: 9123, McpPath: "/mcp"},
	}
	setDeploymentTestBuilds(fixture, map[string]contracts.BuildJob{
		"old": {ID: "old", RepoID: "repo-1", McpID: "svc-1", Tag: "old-tag", Digest: digest,
			ImageRepository: manifest.ImageRepository, Manifest: manifest, Phase: contracts.BuildDone},
	})

	response := do(t, fixture.api, http.MethodPost, "/api/deployments", `{"repoId":"repo-1","mcpId":"svc-1","tag":"old-tag"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("deploy = %d %s", response.Code, response.Body.String())
	}
	deployed := decodeObject(t, response)
	if deployed["image"] != manifest.ImageRepository+":old-tag" || deployed["manifestCommit"] != manifest.Commit || deployed["digest"] != digest {
		t.Fatalf("deployment lost build provenance: %+v", deployed)
	}
	runtime, _ := deployed["runtime"].(map[string]any)
	if runtime["port"] != float64(9123) {
		t.Fatalf("deployed runtime = %+v, want build-time port 9123", runtime)
	}
}

func TestDeployRejectsRetiredReleaseID(t *testing.T) {
	fixture := newAPIFixture(t, false)
	for _, field := range []string{`"releaseId":"old"`, `"releaseId":"old","tag":"v1"`, `"releaseId":null,"tag":"v1"`} {
		response := do(t, fixture.api, http.MethodPost, "/api/deployments", `{"repoId":"repo-1","mcpId":"svc-1",`+field+`}`)
		if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "releaseId is no longer supported") {
			t.Errorf("deploy with %s = %d %s", field, response.Code, response.Body.String())
		}
	}
	if deployment, err := fixture.plane.Deployments().Get(t.Context(), "svc-1"); err != nil || deployment != nil {
		t.Fatalf("rejected request changed deployment: %v, %v", deployment, err)
	}
}

func TestDeployExistingTagRejectsUnknownOrIncompleteBuild(t *testing.T) {
	for _, tc := range []struct {
		name string
		jobs map[string]contracts.BuildJob
	}{
		{name: "unknown", jobs: nil},
		{name: "manifest without registry digest", jobs: map[string]contracts.BuildJob{
			"old": {ID: "old", RepoID: "repo-1", McpID: "svc-1", Tag: "old-tag", Phase: contracts.BuildDone,
				ImageRepository: "registry/svc", Manifest: &contracts.CatalogMcp{RepoID: "repo-1", ID: "svc-1", Commit: "old-commit", ImageRepository: "registry/svc"}},
		}},
		{name: "missing manifest", jobs: map[string]contracts.BuildJob{
			"legacy": {ID: "legacy", RepoID: "repo-1", McpID: "svc-1", Tag: "old-tag", Phase: contracts.BuildDone},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newAPIFixture(t, false)
			setDeploymentTestBuilds(fixture, tc.jobs)
			response := do(t, fixture.api, http.MethodPost, "/api/deployments", `{"repoId":"repo-1","mcpId":"svc-1","tag":"old-tag"}`)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("deploy = %d %s, want 400", response.Code, response.Body.String())
			}
			deployed, err := fixture.plane.Deployments().Get(t.Context(), "svc-1")
			if err != nil || deployed != nil {
				t.Fatalf("rejected tag changed deployment: %+v, %v", deployed, err)
			}
		})
	}
}

func TestDeploymentBuildForTagRejectsAmbiguousDeclaredTag(t *testing.T) {
	jobs := []contracts.BuildJob{}
	for _, commit := range []string{"old", "new"} {
		jobs = append(jobs, contracts.BuildJob{
			RepoID: "repo-1", McpID: "svc-1", Tag: commit, Phase: contracts.BuildDone,
			Digest: "sha256:" + strings.Repeat("a", 64),
			Manifest: &contracts.CatalogMcp{RepoID: "repo-1", ID: "svc-1", Commit: commit,
				ImageRepository: "registry.example.test/svc-1", ImageTags: []string{"stable"}},
			ImageRepository: "registry.example.test/svc-1",
		})
	}
	if _, err := deploymentBuildForTag(jobs, "repo-1", "svc-1", "stable"); err == nil || !strings.Contains(err.Error(), "多次成功构建") {
		t.Fatalf("ambiguous mutable tag: %v", err)
	}
	if selected, err := deploymentBuildForTag(jobs, "repo-1", "svc-1", "old"); err != nil || selected == nil || selected.Manifest.Commit != "old" {
		t.Fatalf("unique generated tag = %+v, %v", selected, err)
	}
}
