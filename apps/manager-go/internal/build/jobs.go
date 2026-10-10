package build

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/mcp-platform/contracts"
)

// List returns every build job, newest first.
func (m *Manager) List(ctx context.Context) ([]contracts.BuildJob, error) {
	if _, err := m.store.Load(ctx); err != nil {
		return nil, err
	}
	document := m.store.Get()
	jobs := make([]contracts.BuildJob, 0, len(document.Jobs))
	for _, job := range document.Jobs {
		jobs = append(jobs, job)
	}
	sort.Slice(jobs, func(left, right int) bool {
		if jobs[left].CreatedAt != jobs[right].CreatedAt {
			return jobs[left].CreatedAt > jobs[right].CreatedAt
		}
		// Deterministic tie-break: the document is a map, so equal millisecond
		// timestamps would otherwise order randomly.
		return jobs[left].ID > jobs[right].ID
	})
	return jobs, nil
}

// Job returns one build job, or nil when it is unknown.
func (m *Manager) Job(ctx context.Context, id string) (*contracts.BuildJob, error) {
	if _, err := m.store.Load(ctx); err != nil {
		return nil, err
	}
	job, ok := m.store.Get().Jobs[id]
	if !ok {
		return nil, nil
	}
	snapshot := job
	return &snapshot, nil
}

// Trigger queues a build for repoID/mcpID at ref, defaulting to the
// repository's configured ref. It returns the queued job; execution continues
// in the background.
func (m *Manager) Trigger(ctx context.Context, repoID, mcpID, ref string) (*contracts.BuildJob, error) {
	if _, err := m.store.Load(ctx); err != nil {
		return nil, err
	}
	// `ref` is recorded verbatim, empty by default. The TypeScript trigger
	// writes `ref: ""` unconditionally and lets the resolved commit land in
	// `commit`; resolving the repository's configured ref here made the POST
	// response differ from the Node Manager's for no consumer's benefit.
	job := contracts.BuildJob{
		ID:        uuid.NewString(),
		RepoID:    repoID,
		McpID:     mcpID,
		Ref:       strings.TrimSpace(ref),
		Phase:     contracts.BuildQueued,
		CreatedAt: nowISO(),
	}
	if _, err := m.store.Mutate(ctx, func(document *BuildsDocument) error {
		document.Jobs[job.ID] = job
		return nil
	}); err != nil {
		return nil, err
	}
	m.queue.Enqueue(job.ID)
	return &job, nil
}

// Retry starts a fresh job for the same repository MCP when the given job
// failed or was canceled. It returns nil when the job is unknown or still in a
// non-terminal phase. The persistent BuildKit cache makes the rebuild cheap.
func (m *Manager) Retry(ctx context.Context, id string) (*contracts.BuildJob, error) {
	if _, err := m.store.Load(ctx); err != nil {
		return nil, err
	}
	job, ok := m.store.Get().Jobs[id]
	if !ok || (job.Phase != contracts.BuildFailed && job.Phase != contracts.BuildCanceled) {
		return nil, nil
	}
	return m.Trigger(ctx, job.RepoID, job.McpID, "")
}

// Status probes the configured builder. It never panics: a missing executor is
// reported as an error status.
func (m *Manager) Status(ctx context.Context) (BuildkitStatus, error) {
	if m.executor == nil {
		return BuildkitStatus{}, fmt.Errorf("build: no executor configured")
	}
	status, err := m.executor.Probe(ctx)
	if status.Builder == "" {
		status.Builder = m.builder
	}
	if err != nil {
		return status, err
	}
	return status, nil
}
