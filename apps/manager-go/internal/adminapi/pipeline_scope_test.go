package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/deploy"
	"github.com/mcp-platform/manager/internal/pipeline"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
	"github.com/mcp-platform/manager/internal/testfixture"
)

type pinnedCatalog struct{ testfixture.Catalog }

func (c pinnedCatalog) ResolveMCPAtRef(ctx context.Context, repo, mcp, ref string) (*contracts.CatalogMcp, error) {
	entry, err := c.FindMCP(ctx, repo, mcp)
	if entry != nil {
		entry.Commit = ref
	}
	return entry, err
}

func TestRecoveredModelPipelineCannotTakeAnInstanceClaimedAfterAdmission(t *testing.T) {
	f := newAPIFixture(t, false)
	f.plane.Pipelines().PauseWork()
	body := json.RawMessage(`{"repoId":"repo-1","mcpId":"svc-1","ref":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)
	result, err := f.api.Execute(t.Context(), "create_pipeline", body, scopedTestGrant("svc-1"))
	if err != nil {
		t.Fatal(err)
	}
	created := result.(map[string]any)
	if _, exposed := created["expectedTarget"]; exposed {
		t.Fatal("model creation exposed the queue precondition")
	}
	id := created["id"].(string)
	for _, path := range []string{"/api/pipelines", "/api/pipelines/" + id} {
		response := do(t, f.api, http.MethodGet, path, "")
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), id) || strings.Contains(response.Body.String(), "expectedTarget") {
			t.Fatalf("unexpected pipeline response from %s: %s", path, response.Body.String())
		}
	}
	deployments := f.plane.Deployments()
	manifest := &contracts.CatalogMcp{RepoID: "private-repo", ID: "private", Commit: "other-commit", ImageRepository: "registry.test/private"}
	existing, err := deployments.Deploy(t.Context(), deploy.Request{RepoID: manifest.RepoID, McpID: manifest.ID, DeployID: "svc-1", Manifest: manifest, Tag: "v1"})
	if err != nil || existing.State != contracts.DeploymentHealthy {
		t.Fatalf("unable to create the private instance: %v", err)
	}
	settled := make(chan contracts.Pipeline, 1)
	builds := build.New(build.Options{Store: docstore.NewFile(filepath.Join(f.dir, "builds.json"), build.DefaultDocument, build.NormalizeDocument),
		Catalog: pinnedCatalog{}, Executor: testfixture.BuildExecutor{}, LogDirectory: t.TempDir()})
	recovered := pipeline.New(pipeline.Options{
		Store:  docstore.NewFile(filepath.Join(f.dir, "pipelines.json"), pipeline.DefaultDocument, pipeline.NormalizeDocument),
		Builds: builds, Deployments: pipelineDeployments{manager: deployments}, PollInterval: time.Millisecond,
		OnSettled: func(_ context.Context, p contracts.Pipeline, _ *contracts.Deployment) error { settled <- p; return nil },
	})
	t.Cleanup(func() {
		recovered.StopWork()
		builds.StopWork()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := recovered.WaitWork(ctx); err != nil {
			t.Error(err)
		}
		if err := builds.WaitWork(ctx); err != nil {
			t.Error(err)
		}
	})
	if err := recovered.PrepareRecovery(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-settled:
		if p.ID != id || p.Phase != contracts.PipelineFailed || p.Stage != "deploy" || !strings.Contains(p.Error, deploy.ErrTargetChanged.Error()) {
			t.Fatalf("unexpected result after replacing the target: %+v", p)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("recovered pipeline did not settle")
	}
	after, err := deployments.Get(t.Context(), existing.ID)
	if err != nil || !reflect.DeepEqual(after, existing) {
		t.Fatal("the model's pipeline changed another MCP's deployment")
	}
}
