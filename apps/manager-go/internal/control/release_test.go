package control

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/deploy"
	"github.com/mcp-platform/manager/internal/market"
	mcpchecks "github.com/mcp-platform/manager/internal/mcp/checks"
	mcpregistry "github.com/mcp-platform/manager/internal/mcp/registry"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
	"github.com/mcp-platform/manager/internal/testfixture"
)

func releaseControlFixture(t *testing.T) (*Plane, *docstore.Store[deploy.Document], contracts.BuildJob) {
	t.Helper()
	commit, digest := strings.Repeat("a", 40), "sha256:"+strings.Repeat("b", 64)
	manifest := &contracts.CatalogMcp{RepoID: "repo", ID: "svc", Commit: commit, ImageRepository: "registry.test/mcp/svc", Runtime: contracts.McpRuntimeSpec{Port: 8080}}
	artifact := contracts.BuildJob{ID: "build", RepoID: "repo", McpID: "svc", Commit: commit, Digest: digest, Tag: "build-one", ImageRepository: manifest.ImageRepository, Manifest: manifest, Phase: contracts.BuildDone, Checks: []contracts.BuildCheck{{ID: "source", Status: "passed"}, {ID: "configuration", Status: "passed"}, {ID: "image", Status: "passed"}}}
	builds := build.New(build.Options{Store: docstore.NewFile(filepath.Join(t.TempDir(), "builds.json"), func() build.Document {
		return build.Document{Version: 1, Jobs: map[string]contracts.BuildJob{artifact.ID: artifact}}
	}, build.NormalizeDocument)})
	installation := contracts.Deployment{ID: "instance", RepoID: "repo", McpID: "svc", Image: artifact.ImageRepository + ":" + artifact.Tag, Digest: digest, ManifestCommit: commit, State: contracts.DeploymentHealthy, InternalURL: "http://runtime/mcp", ContainerID: "container-one", Runtime: &manifest.Runtime}
	store := docstore.NewFile(filepath.Join(t.TempDir(), "deployments.json"), func() deploy.Document {
		return deploy.Document{Version: 1, Deployments: map[string]contracts.Deployment{installation.ID: installation}}
	}, deploy.NormalizeDocument)
	deployments := deploy.New(deploy.Options{Store: store})
	gateway := testfixture.NewGateway(t)
	registry := mcpregistry.New(mcpregistry.Options{GatewayBaseURL: gateway.URL})
	t.Cleanup(func() { _ = registry.CloseAll(context.Background()) })
	if snapshot, err := registry.Reload(t.Context(), installation.ID, DeploymentServerConfigs(&installation)[0].Config); err != nil || snapshot.Status != mcpstate.ServerConnected {
		t.Fatalf("registry: %+v %v", snapshot, err)
	}
	return New(Options{Builds: builds, Deployments: deployments, Registry: registry}), store, artifact
}

func TestReleaseBuildMustMatchEveryArtifactIdentityField(t *testing.T) {
	plane, _, artifact := releaseControlFixture(t)
	installation, err := plane.Deployments().Get(t.Context(), "instance")
	if err != nil {
		t.Fatal(err)
	}
	if releaseBuildForDeployment([]contracts.BuildJob{artifact}, *installation) == nil {
		t.Fatal("valid artifact rejected")
	}
	for _, field := range []string{"repo", "mcp", "commit", "digest", "repository", "source-revision", "manifest", "phase"} {
		t.Run(field, func(t *testing.T) {
			job := artifact
			manifest := *artifact.Manifest
			job.Manifest = &manifest
			switch field {
			case "repo":
				job.RepoID = "other"
			case "mcp":
				job.McpID = "other"
			case "commit":
				job.Commit = strings.Repeat("c", 40)
			case "digest":
				job.Digest = "sha256:" + strings.Repeat("c", 64)
			case "repository":
				job.ImageRepository = "other.test/svc"
			case "source-revision":
				job.SourceRevision = "different"
			case "manifest":
				job.Manifest = nil
			case "phase":
				job.Phase = contracts.BuildFailed
			}
			if releaseBuildForDeployment([]contracts.BuildJob{job}, *installation) != nil {
				t.Fatal("mismatched artifact accepted")
			}
		})
	}
}

func TestReleaseCandidateFingerprintBindsWarningsAndRejectsRuntimeChanges(t *testing.T) {
	plane, store, _ := releaseControlFixture(t)
	key := market.Key("repository", "repo", "svc")
	message := "first warning with https://user:secret@example.test/resource"
	probe := func(context.Context, mcpstate.ServerSnapshot, mcpchecks.Gateway) contracts.McpConformanceReport {
		return contracts.McpConformanceReport{Status: "passed", StartedAt: "changes every time", Checks: []any{map[string]string{"id": "app-http://user:secret@example.test", "status": "warning", "message": message}}}
	}
	first, _, err := plane.checkMarketRelease(t.Context(), key, "instance", probe)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := plane.checkMarketRelease(t.Context(), key, "instance", probe)
	if err != nil || first.Fingerprint != second.Fingerprint || first.Quality.Status != "warning" {
		t.Fatalf("unstable check fingerprint: %+v %v", second, err)
	}
	for _, check := range first.Quality.Checks {
		if strings.Contains(check.ID+check.Label, "secret") || strings.Contains(check.ID+check.Label, "http") {
			t.Fatal("raw resource detail escaped public evidence")
		}
	}
	message = "a different warning"
	changed, _, err := plane.checkMarketRelease(t.Context(), key, "instance", probe)
	if err != nil || changed.Fingerprint == first.Fingerprint {
		t.Fatalf("new warning reused old confirmation: %+v %v", changed, err)
	}
	_, _, err = plane.checkMarketRelease(t.Context(), key, "instance", func(ctx context.Context, _ mcpstate.ServerSnapshot, _ mcpchecks.Gateway) contracts.McpConformanceReport {
		_, writeErr := store.Mutate(ctx, func(document *deploy.Document) error {
			value := document.Deployments["instance"]
			value.ContainerID = "replaced"
			document.Deployments[value.ID] = value
			return nil
		})
		if writeErr != nil {
			t.Fatal(writeErr)
		}
		return contracts.McpConformanceReport{Status: "passed", Checks: []any{map[string]string{"id": "protocol", "status": "pass"}}}
	})
	if !errors.Is(err, ErrReleaseCandidateChanged) {
		t.Fatalf("deployment changed during check: %v", err)
	}
}

func TestReleaseCandidateFailsClosedOnUnknownAndOversizedChecks(t *testing.T) {
	plane, _, _ := releaseControlFixture(t)
	for _, mode := range []string{"unavailable", "unknown-status", "budget"} {
		t.Run(mode, func(t *testing.T) {
			candidate, _, err := plane.checkMarketRelease(t.Context(), market.Key("repository", "repo", "svc"), "instance", func(context.Context, mcpstate.ServerSnapshot, mcpchecks.Gateway) contracts.McpConformanceReport {
				if mode == "unavailable" {
					return contracts.McpConformanceReport{Status: "unavailable"}
				}
				status := "unrecognized"
				count := 1
				if mode == "budget" {
					status = "pass"
					count = 300
				}
				checks := make([]any, count)
				for i := range checks {
					checks[i] = map[string]string{"id": "protocol", "status": status}
				}
				return contracts.McpConformanceReport{Status: "passed", Checks: checks}
			})
			if err != nil {
				t.Fatal(err)
			}
			if candidate.Quality.Status == "passed" || candidate.Quality.Status == "warning" || len(candidate.Quality.Checks) > 256 {
				t.Fatalf("unsafe evidence accepted: %+v", candidate.Quality)
			}
		})
	}
}

func TestReleaseInventoryIdentityIncludesSchemaButIgnoresListingOrder(t *testing.T) {
	first := map[string]any{"name": "query", "inputSchema": map[string]any{"type": "object"}}
	second := map[string]any{"name": "save"}
	before := releaseHash(releaseInventory([]map[string]any{first, second}))
	if reordered := releaseHash(releaseInventory([]map[string]any{second, first})); reordered != before {
		t.Fatal("inventory order changed artifact confirmation")
	}
	changed := map[string]any{"name": "query", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"unsafe": map[string]any{"type": "string"}}}}
	if releaseHash(releaseInventory([]map[string]any{changed, second})) == before {
		t.Fatal("same-count schema change reused artifact confirmation")
	}
}
