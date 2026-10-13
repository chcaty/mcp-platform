package control

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
)

// fakePipelineBuilds is an in-memory PipelineBuilds.
type fakePipelineBuilds struct {
	mu          sync.Mutex
	jobs        map[string]*contracts.BuildJob
	triggered   []*contracts.BuildJob
	triggeredCh chan string
	// autoCompleteTag, when set, makes Trigger return an already successful job.
	autoCompleteTag string
	triggerErr      error
	jobErr          error
}

func newFakePipelineBuilds() *fakePipelineBuilds {
	return &fakePipelineBuilds{
		jobs:        map[string]*contracts.BuildJob{},
		triggeredCh: make(chan string, 16),
	}
}

func (f *fakePipelineBuilds) Trigger(_ context.Context, repoID, mcpID, ref string) (*contracts.BuildJob, error) {
	if f.triggerErr != nil {
		return nil, f.triggerErr
	}
	job := &contracts.BuildJob{
		ID:        uuid.NewString(),
		RepoID:    repoID,
		McpID:     mcpID,
		Ref:       ref,
		Phase:     contracts.BuildBuilding,
		CreatedAt: pipelineNowISO(),
	}
	if f.autoCompleteTag != "" {
		job.Phase = contracts.BuildDone
		job.Tag = f.autoCompleteTag
		job.Digest = "sha256:" + strings.Repeat("a", 64)
		job.Manifest = &contracts.CatalogMcp{RepoID: repoID, ID: mcpID, Commit: "test-commit", ImageRepository: "registry.test/mcp"}
		job.FinishedAt = pipelineNowISO()
	}
	f.mu.Lock()
	f.jobs[job.ID] = job
	f.triggered = append(f.triggered, job)
	f.mu.Unlock()
	select {
	case f.triggeredCh <- job.ID:
	default:
	}
	return job, nil
}

func (f *fakePipelineBuilds) Job(_ context.Context, id string) (*contracts.BuildJob, error) {
	if f.jobErr != nil {
		return nil, f.jobErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	job, ok := f.jobs[id]
	if !ok {
		return nil, nil
	}
	copy := *job
	return &copy, nil
}

func (f *fakePipelineBuilds) Retry(ctx context.Context, id string) (*contracts.BuildJob, error) {
	return f.Job(ctx, id)
}

func (f *fakePipelineBuilds) complete(id, tag string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if job, ok := f.jobs[id]; ok {
		job.Phase = contracts.BuildDone
		job.Tag = tag
		job.Digest = "sha256:" + strings.Repeat("a", 64)
		job.Manifest = &contracts.CatalogMcp{RepoID: job.RepoID, ID: job.McpID, Commit: "test-commit", ImageRepository: "registry.test/mcp"}
		job.FinishedAt = pipelineNowISO()
	}
}

func (f *fakePipelineBuilds) fail(id, message string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if job, ok := f.jobs[id]; ok {
		job.Phase = contracts.BuildFailed
		job.Error = message
		job.FinishedAt = pipelineNowISO()
	}
}

func (f *fakePipelineBuilds) triggeredIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := make([]string, 0, len(f.triggered))
	for _, job := range f.triggered {
		ids = append(ids, job.ID)
	}
	return ids
}

// fakePipelineDeployments is an in-memory PipelineDeployments.
type fakePipelineDeployments struct {
	mu      sync.Mutex
	calls   []PipelineDeployOptions
	gate    chan struct{}
	result  contracts.Deployment
	err     error
	started chan struct{}
}

func (f *fakePipelineDeployments) Deploy(ctx context.Context, options PipelineDeployOptions) (*contracts.Deployment, error) {
	f.mu.Lock()
	f.calls = append(f.calls, options)
	f.mu.Unlock()
	if f.started != nil {
		select {
		case f.started <- struct{}{}:
		default:
		}
	}
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if f.err != nil {
		return nil, f.err
	}
	deployment := f.result
	return &deployment, nil
}

func (f *fakePipelineDeployments) Get(_ context.Context, id string) (*contracts.Deployment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.result.ID == id {
		deployment := f.result
		return &deployment, nil
	}
	return nil, nil
}

func (f *fakePipelineDeployments) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakePipelineDeployments) firstCall() (PipelineDeployOptions, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return PipelineDeployOptions{}, false
	}
	return f.calls[0], true
}

// pipelineSettledCall records one OnSettled invocation.
type pipelineSettledCall struct {
	pipeline   contracts.Pipeline
	deployment *contracts.Deployment
}

// newPipelineTestStore creates a file-backed pipeline document store.
func newPipelineTestStore(t *testing.T) database.StateStore[PipelinesDocument] {
	t.Helper()
	return database.NewFileDocStore(filepath.Join(t.TempDir(), "pipelines.json"), CreateDefaultPipelines, NormalizePipelinesDocument)
}

// waitForPipelineCondition polls until condition holds or the deadline passes.
func waitForPipelineCondition(t *testing.T, description string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", description)
}

func TestPipelineRunsBuildThenDeploy(t *testing.T) {
	ctx := context.Background()
	builds := newFakePipelineBuilds()
	deployments := &fakePipelineDeployments{
		gate:   make(chan struct{}),
		result: contracts.Deployment{ID: "dep-1", State: contracts.DeploymentHealthy},
	}
	settled := make(chan pipelineSettledCall, 4)
	manager := NewComboManager(ComboOptions{
		Store:        newPipelineTestStore(t),
		Builds:       builds,
		Deployments:  deployments,
		PollInterval: 2 * time.Millisecond,
		Concurrency:  1,
		OnSettled: func(_ context.Context, pipeline contracts.Pipeline, deployment *contracts.Deployment) error {
			settled <- pipelineSettledCall{pipeline: pipeline, deployment: deployment}
			return nil
		},
	})

	pipeline, err := manager.Trigger(ctx, TriggerOptions{
		RepoID:       "repo",
		McpID:        "mcp",
		DeployID:     "instance-1",
		Resources:    &contracts.McpDockerResources{CPUs: 1.5, Memory: "512m"},
		EnvOverrides: contracts.DeploymentEnvOverrides{"LOG_LEVEL": {Kind: "literal", Value: "debug"}},
	})
	if err != nil {
		t.Fatalf("Trigger() error = %v", err)
	}
	if pipeline.Phase != contracts.PipelineQueued {
		t.Fatalf("Trigger() phase = %q, want queued", pipeline.Phase)
	}
	if pipeline.ID == "" {
		t.Fatal("Trigger() did not assign a pipeline id")
	}
	if pipeline.CreatedAt == "" {
		t.Fatal("Trigger() did not set createdAt")
	}

	// The pipeline moves to building before it triggers the build, so the phase
	// is already observable once the build exists.
	var buildID string
	waitForPipelineCondition(t, "the build to be triggered and recorded", func() bool {
		ids := builds.triggeredIDs()
		if len(ids) == 0 {
			return false
		}
		buildID = ids[0]
		// The fake records the id inside Trigger, but the pipeline persists it right
		// after Trigger returns. Waiting for the recorded id as well closes that
		// window, which is what made this test flaky.
		current, err := manager.Get(ctx, pipeline.ID)
		return err == nil && current.BuildID == buildID
	})
	current, err := manager.Get(ctx, pipeline.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if current.Phase != contracts.PipelineBuilding {
		t.Fatalf("phase = %q, want building", current.Phase)
	}
	if current.BuildID != buildID {
		t.Fatalf("buildId = %q, want %q", current.BuildID, buildID)
	}
	if deployments.callCount() != 0 {
		t.Fatal("the deployment started before the build finished")
	}

	builds.complete(buildID, "20250907-193312")
	waitForPipelineCondition(t, "the deployment to start", func() bool {
		return deployments.callCount() == 1
	})
	current, err = manager.Get(ctx, pipeline.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if current.Phase != contracts.PipelineDeploying {
		t.Fatalf("phase = %q, want deploying", current.Phase)
	}
	if current.Tag != "20250907-193312" {
		t.Fatalf("tag = %q, want the build tag", current.Tag)
	}
	options, ok := deployments.firstCall()
	if !ok {
		t.Fatal("no deploy call recorded")
	}
	if options.Resume {
		t.Fatal("a first-run pipeline must not deploy with resume semantics")
	}
	if options.RepoID != "repo" || options.McpID != "mcp" || options.Tag != "20250907-193312" || options.DeployID != "instance-1" {
		t.Fatalf("deploy options = %+v, want the pipeline target", options)
	}
	if options.Manifest == nil || options.Manifest.Commit != "test-commit" || options.Digest != "sha256:"+strings.Repeat("a", 64) {
		t.Fatalf("deploy options lost the build artifact: %+v", options)
	}
	if options.Resources == nil || options.Resources.CPUs != 1.5 || options.Resources.Memory != "512m" {
		t.Fatalf("deploy resources = %+v, want the pipeline overrides", options.Resources)
	}
	if options.EnvOverrides["LOG_LEVEL"].Value != "debug" {
		t.Fatalf("deploy env overrides = %+v, want the pipeline overrides", options.EnvOverrides)
	}

	close(deployments.gate)
	waitForPipelineCondition(t, "the pipeline to finish", func() bool {
		current, err := manager.Get(ctx, pipeline.ID)
		return err == nil && current != nil && current.Phase == contracts.PipelineDone
	})
	current, err = manager.Get(ctx, pipeline.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if current.DeploymentID != "dep-1" {
		t.Fatalf("deploymentId = %q, want dep-1", current.DeploymentID)
	}
	if current.FinishedAt == "" {
		t.Fatal("finished pipeline has no finishedAt")
	}
	if current.Error != "" {
		t.Fatalf("finished pipeline error = %q, want empty", current.Error)
	}

	select {
	case call := <-settled:
		if call.pipeline.ID != pipeline.ID || call.pipeline.Phase != contracts.PipelineDone {
			t.Fatalf("OnSettled received %+v, want the done pipeline", call.pipeline)
		}
		if call.deployment == nil || call.deployment.ID != "dep-1" {
			t.Fatalf("OnSettled deployment = %+v, want dep-1", call.deployment)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("OnSettled was not called")
	}
}

func TestPipelineFailsWhenBuildFails(t *testing.T) {
	ctx := context.Background()
	builds := newFakePipelineBuilds()
	deployments := &fakePipelineDeployments{result: contracts.Deployment{ID: "dep-1", State: contracts.DeploymentHealthy}}
	settled := make(chan pipelineSettledCall, 4)
	manager := NewComboManager(ComboOptions{
		Store:        newPipelineTestStore(t),
		Builds:       builds,
		Deployments:  deployments,
		PollInterval: 2 * time.Millisecond,
		OnSettled: func(_ context.Context, pipeline contracts.Pipeline, deployment *contracts.Deployment) error {
			settled <- pipelineSettledCall{pipeline: pipeline, deployment: deployment}
			return nil
		},
	})

	pipeline, err := manager.Trigger(ctx, TriggerOptions{RepoID: "repo", McpID: "mcp"})
	if err != nil {
		t.Fatalf("Trigger() error = %v", err)
	}
	var buildID string
	waitForPipelineCondition(t, "the build to be triggered", func() bool {
		ids := builds.triggeredIDs()
		if len(ids) == 0 {
			return false
		}
		buildID = ids[0]
		return true
	})
	builds.fail(buildID, "buildkit exploded")

	waitForPipelineCondition(t, "the pipeline to fail", func() bool {
		current, err := manager.Get(ctx, pipeline.ID)
		return err == nil && current != nil && current.Phase == contracts.PipelineFailed
	})
	current, err := manager.Get(ctx, pipeline.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if current.Error != "构建失败：buildkit exploded" {
		t.Fatalf("error = %q, want the build failure", current.Error)
	}
	if current.FinishedAt == "" {
		t.Fatal("failed pipeline has no finishedAt")
	}
	if current.Tag != "" || current.DeploymentID != "" {
		t.Fatalf("failed pipeline kept a tag/deployment: %+v", current)
	}
	if deployments.callCount() != 0 {
		t.Fatal("a failed build must not deploy")
	}

	select {
	case call := <-settled:
		if call.pipeline.Phase != contracts.PipelineFailed {
			t.Fatalf("OnSettled phase = %q, want failed", call.pipeline.Phase)
		}
		if call.deployment != nil {
			t.Fatalf("OnSettled deployment = %+v, want nil", call.deployment)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("OnSettled was not called")
	}
}

func TestPipelineFailsWhenDeploymentFails(t *testing.T) {
	ctx := context.Background()
	builds := newFakePipelineBuilds()
	deployments := &fakePipelineDeployments{result: contracts.Deployment{ID: "dep-1", State: contracts.DeploymentError, Error: "port in use"}}
	manager := NewComboManager(ComboOptions{
		Store:        newPipelineTestStore(t),
		Builds:       builds,
		Deployments:  deployments,
		PollInterval: 2 * time.Millisecond,
	})

	pipeline, err := manager.Trigger(ctx, TriggerOptions{RepoID: "repo", McpID: "mcp"})
	if err != nil {
		t.Fatalf("Trigger() error = %v", err)
	}
	var buildID string
	waitForPipelineCondition(t, "the build to be triggered", func() bool {
		ids := builds.triggeredIDs()
		if len(ids) == 0 {
			return false
		}
		buildID = ids[0]
		return true
	})
	builds.complete(buildID, "tag-1")

	waitForPipelineCondition(t, "the pipeline to fail", func() bool {
		current, err := manager.Get(ctx, pipeline.ID)
		return err == nil && current != nil && current.Phase == contracts.PipelineFailed
	})
	current, err := manager.Get(ctx, pipeline.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if current.Error != "部署失败：port in use" {
		t.Fatalf("error = %q, want the deployment failure", current.Error)
	}
	if current.Tag != "tag-1" {
		t.Fatalf("tag = %q, want the produced tag to be kept", current.Tag)
	}
}

func TestPipelinePrepareRecovery(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "pipelines.json")
	document := CreateDefaultPipelines()
	document.Pipelines["building"] = contracts.Pipeline{ID: "building", RepoID: "repo", McpID: "mcp", Phase: contracts.PipelineBuilding, CreatedAt: "2025-01-01T00:00:00.000Z"}
	document.Pipelines["deploying"] = contracts.Pipeline{ID: "deploying", RepoID: "repo", McpID: "mcp", Phase: contracts.PipelineDeploying, Tag: "tag-1", CreatedAt: "2025-01-01T00:00:00.000Z"}
	document.Pipelines["done"] = contracts.Pipeline{ID: "done", RepoID: "repo", McpID: "mcp", Phase: contracts.PipelineDone, CreatedAt: "2025-01-01T00:00:00.000Z", FinishedAt: "2025-01-01T00:00:02.000Z"}
	document.Pipelines["queued"] = contracts.Pipeline{ID: "queued", RepoID: "repo", McpID: "mcp", Phase: contracts.PipelineQueued, CreatedAt: "2025-01-01T00:00:00.000Z"}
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
	manager := NewComboManager(ComboOptions{
		Store:        database.NewFileDocStore(path, CreateDefaultPipelines, NormalizePipelinesDocument),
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
}

func TestPipelineRetryResumesFromRecordedTag(t *testing.T) {
	ctx := context.Background()
	store := newPipelineTestStore(t)
	if _, err := store.Load(ctx); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if _, err := store.Mutate(ctx, func(document *PipelinesDocument) error {
		document.Pipelines["failed"] = contracts.Pipeline{
			ID:          "failed",
			RepoID:      "repo",
			McpID:       "mcp",
			Tag:         "20250907-193312",
			BuildID:     "build-1",
			VolumeSizes: contracts.DeploymentVolumeSizes{"data": "20Gi"},
			Phase:       contracts.PipelineFailed,
			CreatedAt:   "2025-01-01T00:00:00.000Z",
			Error:       "部署失败：boom",
		}
		document.Pipelines["running"] = contracts.Pipeline{ID: "running", Phase: contracts.PipelineBuilding, CreatedAt: "2025-01-01T00:00:00.000Z"}
		return nil
	}); err != nil {
		t.Fatalf("Mutate() error = %v", err)
	}

	builds := newFakePipelineBuilds()
	builds.jobs["build-1"] = &contracts.BuildJob{
		ID: "build-1", RepoID: "repo", McpID: "mcp", Tag: "20250907-193312",
		Digest:   "sha256:" + strings.Repeat("b", 64),
		Manifest: &contracts.CatalogMcp{RepoID: "repo", ID: "mcp", Commit: "test-commit", ImageRepository: "registry.test/mcp"},
		Phase:    contracts.BuildDone,
	}
	deployments := &fakePipelineDeployments{result: contracts.Deployment{ID: "dep-2", State: contracts.DeploymentHealthy}}
	manager := NewComboManager(ComboOptions{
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

func TestPipelineListReturnsNewestFirst(t *testing.T) {
	ctx := context.Background()
	store := newPipelineTestStore(t)
	if _, err := store.Load(ctx); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if _, err := store.Mutate(ctx, func(document *PipelinesDocument) error {
		document.Pipelines["older"] = contracts.Pipeline{ID: "older", Phase: contracts.PipelineDone, CreatedAt: "2025-01-01T00:00:00.000Z"}
		document.Pipelines["newer"] = contracts.Pipeline{ID: "newer", Phase: contracts.PipelineDone, CreatedAt: "2025-02-01T00:00:00.000Z"}
		return nil
	}); err != nil {
		t.Fatalf("Mutate() error = %v", err)
	}
	manager := NewComboManager(ComboOptions{Store: store})
	pipelines, err := manager.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(pipelines) != 2 || pipelines[0].ID != "newer" || pipelines[1].ID != "older" {
		t.Fatalf("List() = %+v, want newer first", pipelines)
	}
	if _, err := manager.Get(ctx, "missing"); err != nil {
		t.Fatalf("Get() on a missing pipeline error = %v", err)
	}
	missing, err := manager.Get(ctx, "missing")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if missing != nil {
		t.Fatalf("Get() on a missing pipeline = %+v, want nil", missing)
	}
}

func TestNormalizePipelinesDocument(t *testing.T) {
	normalized := NormalizePipelinesDocument(PipelinesDocument{})
	if normalized.Version != 1 {
		t.Fatalf("version = %d, want 1", normalized.Version)
	}
	if normalized.Pipelines == nil {
		t.Fatal("pipelines map is nil, want an empty map")
	}
	normalized = NormalizePipelinesDocument(PipelinesDocument{Version: 4, Pipelines: map[string]contracts.Pipeline{"a": {ID: "a"}}})
	if normalized.Version != 1 || len(normalized.Pipelines) != 1 {
		t.Fatalf("normalized = %+v, want version 1 with the existing pipelines", normalized)
	}
}

// TestSettleHookFailureIsRecordedOnThePipeline pins the error contract.
//
// Build and deploy succeeded, but the route is not usable yet. The failed
// pipeline retains the artifact so retry republishes without rebuilding.
func TestSettleHookFailureIsRecordedOnThePipeline(t *testing.T) {
	ctx := context.Background()
	builds := newFakePipelineBuilds()
	deployments := &fakePipelineDeployments{result: contracts.Deployment{ID: "dep-1", State: contracts.DeploymentHealthy}}
	manager := NewComboManager(ComboOptions{
		Store:        newPipelineTestStore(t),
		Builds:       builds,
		Deployments:  deployments,
		PollInterval: 2 * time.Millisecond,
		OnSettled: func(context.Context, contracts.Pipeline, *contracts.Deployment) error {
			return errors.New("gateway is unreachable")
		},
	})

	pipeline, err := manager.Trigger(ctx, TriggerOptions{RepoID: "repo", McpID: "mcp"})
	if err != nil {
		t.Fatalf("Trigger: %v", err)
	}
	var buildID string
	waitForPipelineCondition(t, "the build to be triggered", func() bool {
		ids := builds.triggeredIDs()
		if len(ids) == 0 {
			return false
		}
		buildID = ids[0]
		return true
	})
	builds.complete(buildID, "20250907-193312")

	waitForPipelineCondition(t, "the settle hook failure to be recorded", func() bool {
		current, err := manager.Get(ctx, pipeline.ID)
		return err == nil && current != nil &&
			(current.Phase == contracts.PipelineDone || current.Phase == contracts.PipelineFailed) &&
			strings.Contains(current.Error, "gateway is unreachable")
	})
	current, err := manager.Get(ctx, pipeline.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if current.Phase != contracts.PipelineFailed {
		t.Fatalf("phase = %q, want failed until the route is published", current.Phase)
	}
	if !strings.Contains(current.Error, "发布路由失败") || !strings.Contains(current.Error, "gateway is unreachable") {
		t.Fatalf("error = %q, want the settle failure recorded", current.Error)
	}
	retried, err := manager.Retry(ctx, pipeline.ID)
	if err != nil || retried == nil || retried.ID == pipeline.ID {
		t.Fatalf("Retry() = %+v, %v", retried, err)
	}
	waitForPipelineCondition(t, "retried route publication", func() bool {
		current, err := manager.Get(ctx, retried.ID)
		return err == nil && current != nil && current.Phase == contracts.PipelineFailed && current.Error != ""
	})
	if len(builds.triggeredIDs()) != 1 || deployments.callCount() != 2 {
		t.Fatalf("route retry rebuilt or skipped deployment: builds=%v deploys=%d", builds.triggeredIDs(), deployments.callCount())
	}
}
