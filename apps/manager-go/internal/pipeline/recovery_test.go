package pipeline

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/lifecycle"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

func TestPipelinePrepareRecovery(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "pipelines.json")
	document := DefaultDocument()
	document.Pipelines["building"] = Record{Pipeline: contracts.Pipeline{ID: "building", RepoID: "repo", McpID: "mcp", Phase: contracts.PipelineBuilding, CreatedAt: "2025-01-01T00:00:00.000Z"}}
	document.Pipelines["deploying"] = Record{Pipeline: contracts.Pipeline{ID: "deploying", RepoID: "repo", McpID: "mcp", Phase: contracts.PipelineDeploying, Tag: "tag-1", CreatedAt: "2025-01-01T00:00:00.000Z"}}
	document.Pipelines["done"] = Record{Pipeline: contracts.Pipeline{ID: "done", RepoID: "repo", McpID: "mcp", Phase: contracts.PipelineDone, CreatedAt: "2025-01-01T00:00:00.000Z", FinishedAt: "2025-01-01T00:00:02.000Z"}}
	previousOwner := lifecycle.DeploymentOwner{RepoID: "repo", McpID: "other-authorized-mcp"}
	document.Pipelines["queued"] = Record{Pipeline: contracts.Pipeline{ID: "queued", RepoID: "repo", McpID: "mcp", Phase: contracts.PipelineQueued, CreatedAt: "2025-01-01T00:00:00.000Z"}, ExpectedTarget: &previousOwner}
	data, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("marshal document: %v", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write document: %v", err)
	}

	builds := newFakePipelineBuilds()
	builds.autoCompleteTag = "tag-2"
	deployments := &fakePipelineDeployments{result: contracts.Deployment{ID: "dep-9", State: contracts.DeploymentHealthy}}
	manager := New(Options{
		Store:        docstore.NewFile(path, DefaultDocument, NormalizeDocument),
		Builds:       builds,
		Deployments:  deployments,
		PollInterval: 2 * time.Millisecond,
	})

	if err := manager.PrepareRecovery(ctx); err != nil {
		t.Fatalf("PrepareRecovery() error = %v", err)
	}

	for _, id := range []string{"building", "deploying"} {
		interrupted, err := manager.Get(ctx, id)
		if err != nil {
			t.Fatalf("Get(%s) error = %v", id, err)
		}
		if interrupted.Phase != contracts.PipelineFailed {
			t.Fatalf("%s phase = %q, want failed", id, interrupted.Phase)
		}
		if interrupted.Error != PipelineInterruptedMessage {
			t.Fatalf("%s error = %q, want the interrupted message", id, interrupted.Error)
		}
		if interrupted.FinishedAt == "" {
			t.Fatalf("%s has no finishedAt", id)
		}
	}

	untouched, err := manager.Get(ctx, "done")
	if err != nil {
		t.Fatalf("Get(done) error = %v", err)
	}
	if untouched.Phase != contracts.PipelineDone || untouched.Error != "" || untouched.FinishedAt != "2025-01-01T00:00:02.000Z" {
		t.Fatalf("terminal pipeline was modified: %+v", untouched)
	}

	waitForPipelineCondition(t, "the re-queued pipeline to finish", func() bool {
		current, err := manager.Get(ctx, "queued")
		return err == nil && current != nil && current.Phase == contracts.PipelineDone
	})
	requeued, err := manager.Get(ctx, "queued")
	if err != nil {
		t.Fatalf("Get(queued) error = %v", err)
	}
	if requeued.DeploymentID != "dep-9" || requeued.Tag != "tag-2" {
		t.Fatalf("re-queued pipeline = %+v, want the deployment recorded", requeued)
	}
	if request, ok := deployments.firstCall(); !ok || request.ExpectedTarget == nil || *request.ExpectedTarget != previousOwner {
		t.Fatal("recovered pipeline lost its deployment authorization boundary")
	}
}

func TestPipelineRetryResumesFromRecordedTag(t *testing.T) {
	ctx := context.Background()
	store := newPipelineTestStore(t)
	if _, err := store.Load(ctx); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if _, err := store.Mutate(ctx, func(document *Document) error {
		document.Pipelines["failed"] = Record{Pipeline: contracts.Pipeline{
			ID:          "failed",
			RepoID:      "repo",
			McpID:       "mcp",
			Tag:         "20250907-193312",
			BuildID:     "build-1",
			VolumeSizes: contracts.DeploymentVolumeSizes{"data": "20Gi"},
			Phase:       contracts.PipelineFailed,
			CreatedAt:   "2025-01-01T00:00:00.000Z",
			Error:       "部署失败：boom",
		}}
		document.Pipelines["running"] = Record{Pipeline: contracts.Pipeline{ID: "running", Phase: contracts.PipelineBuilding, CreatedAt: "2025-01-01T00:00:00.000Z"}}
		return nil
	}); err != nil {
		t.Fatalf("Mutate() error = %v", err)
	}

	builds := newFakePipelineBuilds()
	builds.jobs["build-1"] = &contracts.BuildJob{
		ID: "build-1", RepoID: "repo", McpID: "mcp", Tag: "20250907-193312",
		ImageRepository: "registry.test/mcp",
		Digest:          "sha256:" + strings.Repeat("b", 64),
		Manifest:        &contracts.CatalogMcp{RepoID: "repo", ID: "mcp", Commit: "test-commit", ImageRepository: "registry.test/mcp"},
		Phase:           contracts.BuildDone,
	}
	deployments := &fakePipelineDeployments{result: contracts.Deployment{ID: "dep-2", State: contracts.DeploymentHealthy}}
	manager := New(Options{
		Store:        store,
		Builds:       builds,
		Deployments:  deployments,
		PollInterval: 2 * time.Millisecond,
	})

	retried, err := manager.Retry(ctx, "failed")
	if err != nil {
		t.Fatalf("Retry() error = %v", err)
	}
	if retried == nil || retried.ID == "failed" || retried.Phase != contracts.PipelineQueued {
		t.Fatalf("Retry() = %+v, want a fresh queued pipeline", retried)
	}
	if retried.Tag != "20250907-193312" || retried.BuildID != "build-1" {
		t.Fatalf("Retry() did not carry the recorded tag/build: %+v", retried)
	}
	// The deploy-time PVC size override is part of the pipeline request, so a
	// retry must neither drop it nor lose it on the way to the driver.
	if retried.VolumeSizes["data"] != "20Gi" {
		t.Fatalf("Retry() did not carry the volume sizes: %+v", retried.VolumeSizes)
	}

	waitForPipelineCondition(t, "the retried pipeline to finish", func() bool {
		current, err := manager.Get(ctx, retried.ID)
		return err == nil && current != nil && current.Phase == contracts.PipelineDone
	})
	if ids := builds.triggeredIDs(); len(ids) != 0 {
		t.Fatalf("a retry with a recorded tag rebuilt the image: %v", ids)
	}
	options, ok := deployments.firstCall()
	if !ok {
		t.Fatal("no deploy call recorded")
	}
	if options.Tag != "20250907-193312" || options.RepoID != "repo" || options.McpID != "mcp" {
		t.Fatalf("deploy options = %+v, want the recorded tag", options)
	}
	if options.Manifest == nil || options.Manifest.Commit != "test-commit" || options.Digest != "sha256:"+strings.Repeat("b", 64) {
		t.Fatalf("retry lost the original build artifact: %+v", options)
	}
	if options.VolumeSizes["data"] != "20Gi" {
		t.Fatalf("deploy options lost the volume sizes: %+v", options.VolumeSizes)
	}
	// `resume: Boolean(initial.tag)`: the image was already built and pushed, so
	// the driver must skip the pull and rollout work the earlier attempt did.
	if !options.Resume {
		t.Fatal("a retry with a recorded tag must deploy with resume semantics")
	}

	notFailed, err := manager.Retry(ctx, "running")
	if err != nil {
		t.Fatalf("Retry() error = %v", err)
	}
	if notFailed == nil || notFailed.ID != "running" {
		t.Fatalf("Retry() on a non-failed pipeline = %+v, want it unchanged", notFailed)
	}
	unknown, err := manager.Retry(ctx, "nope")
	if err != nil {
		t.Fatalf("Retry() error = %v", err)
	}
	if unknown != nil {
		t.Fatalf("Retry() on an unknown pipeline = %+v, want nil", unknown)
	}
}

func TestResumeRequiresTheOriginalBuildArtifact(t *testing.T) {
	ctx := t.Context()
	for _, change := range []struct {
		name string
		edit func(*contracts.BuildJob)
	}{
		{"missing digest", func(job *contracts.BuildJob) { job.Digest = "" }},
		{"different source", func(job *contracts.BuildJob) { job.RepoID = "other" }},
		{"different commit", func(job *contracts.BuildJob) { job.Manifest.Commit = "other" }},
		{"failed build", func(job *contracts.BuildJob) { job.Phase = contracts.BuildFailed }},
	} {
		t.Run(change.name, func(t *testing.T) {
			p := contracts.Pipeline{ID: "p", RepoID: "repo", McpID: "svc", BuildID: "child", Tag: "v1", Phase: contracts.PipelineQueued}
			job := &contracts.BuildJob{ID: p.BuildID, RepoID: p.RepoID, McpID: p.McpID, Tag: p.Tag, Phase: contracts.BuildDone,
				Commit: "original", ImageRepository: "registry/svc", Digest: "sha256:" + strings.Repeat("b", 64),
				Manifest: &contracts.CatalogMcp{RepoID: p.RepoID, ID: p.McpID, Commit: "original", ImageRepository: "registry/svc"}}
			change.edit(job)
			store := newPipelineTestStore(t)
			if _, err := store.Load(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Mutate(ctx, func(d *Document) error { d.Pipelines[p.ID] = Record{Pipeline: p}; return nil }); err != nil {
				t.Fatal(err)
			}
			builds := newFakePipelineBuilds()
			builds.jobs[job.ID] = job
			deployments := &fakePipelineDeployments{result: contracts.Deployment{ID: "instance", State: contracts.DeploymentHealthy}}
			manager := New(Options{Store: store, Builds: builds, Deployments: deployments})
			cleanupPipelineWork(t, manager)
			if err := manager.PrepareRecovery(ctx); err != nil {
				t.Fatal(err)
			}
			waitForPipelineCondition(t, "recovered pipeline to settle", func() bool {
				result, _ := manager.Get(ctx, p.ID)
				return result != nil && pipelineTerminalPhases[result.Phase]
			})
			result, err := manager.Get(ctx, p.ID)
			if _, deployed := deployments.firstCall(); err != nil || result.Phase != contracts.PipelineFailed || deployed {
				t.Fatalf("invalid original artifact: pipeline=%+v deployed=%v err=%v", result, deployed, err)
			}
		})
	}
}

func TestNormalizePipelinesDocument(t *testing.T) {
	normalized := NormalizeDocument(Document{})
	if normalized.Version != 1 {
		t.Fatalf("version = %d, want 1", normalized.Version)
	}
	if normalized.Pipelines == nil {
		t.Fatal("pipelines map is nil, want an empty map")
	}
	normalized = NormalizeDocument(Document{Version: 4, Pipelines: map[string]Record{"a": {Pipeline: contracts.Pipeline{ID: "a"}}}})
	if normalized.Version != 1 || len(normalized.Pipelines) != 1 {
		t.Fatalf("normalized = %+v, want version 1 with the existing pipelines", normalized)
	}
}
