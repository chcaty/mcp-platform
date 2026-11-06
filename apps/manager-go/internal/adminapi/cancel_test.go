package adminapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/control"
	"github.com/mcp-platform/manager/internal/pipeline"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

func TestTaskCancellationRoutesRespectScopeAndPhase(t *testing.T) {
	f := newAPIFixture(t, false)
	buildStore := docstore.NewFile("", func() build.Document {
		return build.Document{Jobs: map[string]contracts.BuildJob{
			"queued":  {ID: "queued", RepoID: "repo-1", McpID: "svc-1", Phase: contracts.BuildQueued},
			"foreign": {ID: "foreign", RepoID: "repo-2", McpID: "foreign", Phase: contracts.BuildQueued},
			"done":    {ID: "done", RepoID: "repo-1", McpID: "svc-1", Phase: contracts.BuildDone},
		}}
	}, nil)
	f.configure(func(options *control.Options) {
		options.Builds = build.New(build.Options{Store: buildStore, LogDirectory: t.TempDir()})
	})
	pipelineStore := docstore.NewFile("", func() pipeline.Document {
		return pipeline.Document{Pipelines: map[string]pipeline.Record{
			"queued":    {Pipeline: contracts.Pipeline{ID: "queued", RepoID: "repo-1", McpID: "svc-1", Phase: contracts.PipelineQueued}},
			"foreign":   {Pipeline: contracts.Pipeline{ID: "foreign", RepoID: "repo-2", McpID: "foreign", Phase: contracts.PipelineQueued}},
			"deploying": {Pipeline: contracts.Pipeline{ID: "deploying", RepoID: "repo-1", McpID: "svc-1", Phase: contracts.PipelineDeploying}},
		}}
	}, nil)
	f.configure(func(options *control.Options) {
		options.Pipelines = pipeline.New(pipeline.Options{Store: pipelineStore, Builds: f.options.Builds})
	})
	for _, test := range []struct {
		path   string
		status int
	}{
		{"/api/builds/foreign/cancel", 403}, {"/api/pipelines/foreign/cancel", 403},
		{"/api/builds/missing/cancel", 404}, {"/api/pipelines/missing/cancel", 404},
		{"/api/builds/done/cancel", 409}, {"/api/pipelines/deploying/cancel", 409},
		{"/api/builds/queued/cancel", 200}, {"/api/pipelines/queued/cancel", 200},
		{"/api/builds/queued/cancel", 200}, {"/api/pipelines/queued/cancel", 200},
	} {
		w := scopedSecretRequest(f.api, scopedTestGrant(), http.MethodPost, test.path, "")
		if w.Code != test.status {
			t.Fatalf("%s: %d %s", test.path, w.Code, w.Body.String())
		}
		if test.status == 200 {
			body := decodeObject(t, w)
			if body["phase"] != "canceled" || body["finishedAt"] == "" || body["actions"] == nil {
				t.Fatalf("bad accepted result: %+v", body)
			}
			if body["actions"].(map[string]any)["cancel"].(map[string]any)["allowed"] != false {
				t.Fatal("terminal task still offers cancellation")
			}
		}
	}
	ctx := context.Background()
	if foreign, _ := f.plane.Builds().Job(ctx, "foreign"); foreign.Phase != contracts.BuildQueued {
		t.Fatal("foreign build changed")
	}
	if foreign, _ := f.plane.Pipelines().Get(ctx, "foreign"); foreign.Phase != contracts.PipelineQueued {
		t.Fatal("foreign pipeline changed")
	}
	if deploying, _ := f.plane.Pipelines().Get(ctx, "deploying"); deploying.Phase != contracts.PipelineDeploying {
		t.Fatal("deployment boundary changed")
	}
	for _, path := range []string{"/api/builds/queued/cancel", "/api/pipelines/queued/cancel"} {
		if w := do(t, f.api, http.MethodPost, path, ""); w.Code != http.StatusOK {
			t.Fatalf("Console cancellation without an account: %d", w.Code)
		}
		w := scopedSecretRequest(f.api, scopedTestGrant(), http.MethodGet, path, "")
		if w.Code != 405 || w.Header().Get("Allow") != "POST" {
			t.Fatalf("wrong cancellation method: %d", w.Code)
		}
	}
	f.configure(func(options *control.Options) { options.Hosting.Capabilities.Builds = false })
	f.configure(func(options *control.Options) { options.Hosting.Capabilities.Pipelines = false })
	for _, path := range []string{"/api/builds/queued/cancel", "/api/pipelines/queued/cancel"} {
		if w := scopedSecretRequest(f.api, scopedTestGrant(), http.MethodPost, path, ""); w.Code != 409 {
			t.Fatalf("disabled capability: %d", w.Code)
		}
	}
}
