package pipeline

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/mcp-platform/contracts"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

// fakePipelineBuilds is an in-memory Builds.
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
	return f.TriggerWithPreset(context.Background(), repoID, mcpID, ref, "")
}

func (f *fakePipelineBuilds) TriggerWithPreset(_ context.Context, repoID, mcpID, ref, preset string) (*contracts.BuildJob, error) {
	return f.TriggerWithID(context.Background(), uuid.NewString(), repoID, mcpID, ref, preset)
}

func (f *fakePipelineBuilds) TriggerWithID(_ context.Context, id, repoID, mcpID, ref, preset string) (*contracts.BuildJob, error) {
	if f.triggerErr != nil {
		return nil, f.triggerErr
	}
	job := &contracts.BuildJob{
		ID:             id,
		RepoID:         repoID,
		McpID:          mcpID,
		Ref:            ref,
		PipIndexPreset: preset,
		Phase:          contracts.BuildBuilding,
		CreatedAt:      pipelineNowISO(),
	}
	if f.autoCompleteTag != "" {
		job.Phase = contracts.BuildDone
		job.Tag = f.autoCompleteTag
		job.Digest = "sha256:" + strings.Repeat("a", 64)
		job.Manifest = &contracts.CatalogMcp{RepoID: repoID, ID: mcpID, Commit: "test-commit", ImageRepository: "registry.test/mcp"}
		job.Commit, job.ImageRepository = job.Manifest.Commit, job.Manifest.ImageRepository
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

func (f *fakePipelineBuilds) Cancel(ctx context.Context, id string) (*contracts.BuildJob, error) {
	f.mu.Lock()
	if job := f.jobs[id]; job != nil && pipelineWaitingBuildPhases[job.Phase] {
		job.Phase = contracts.BuildCanceled
	}
	f.mu.Unlock()
	return f.Job(ctx, id)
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
		job.Commit, job.ImageRepository = job.Manifest.Commit, job.Manifest.ImageRepository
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

// fakePipelineDeployments is an in-memory Deployments.
type fakePipelineDeployments struct {
	mu      sync.Mutex
	calls   []DeploymentRequest
	gate    chan struct{}
	result  contracts.Deployment
	err     error
	started chan struct{}
}

func (f *fakePipelineDeployments) Deploy(ctx context.Context, options DeploymentRequest) (*contracts.Deployment, error) {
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

func (f *fakePipelineDeployments) firstCall() (DeploymentRequest, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return DeploymentRequest{}, false
	}
	return f.calls[0], true
}

// pipelineSettledCall records one OnSettled invocation.
type pipelineSettledCall struct {
	pipeline   contracts.Pipeline
	deployment *contracts.Deployment
}

// newPipelineTestStore creates a file-backed pipeline document store.
func newPipelineTestStore(t *testing.T) statestore.Store[Document] {
	t.Helper()
	return docstore.NewFile(filepath.Join(t.TempDir(), "pipelines.json"), DefaultDocument, NormalizeDocument)
}

// Register after creating the store so LIFO cleanup waits for background writes
// before testing.TempDir removes the file-backed store's directory.
func cleanupPipelineWork(t *testing.T, manager *Manager) {
	t.Helper()
	t.Cleanup(func() {
		manager.StopWork()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := manager.WaitWork(ctx); err != nil {
			t.Errorf("wait for pipeline test workers: %v", err)
		}
	})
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
