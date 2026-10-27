package build

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/lifecycle"
)

// List returns every build job, newest first.
func (m *Manager) List(ctx context.Context) ([]contracts.BuildJob, error) {
	jobs, err := database.ReadProjection(ctx, m.store, func(document BuildsDocument) []contracts.BuildJob {
		jobs := make([]contracts.BuildJob, 0, len(document.Jobs))
		for _, job := range document.Jobs {
			jobs = append(jobs, job)
		}
		return jobs
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(jobs, func(left, right int) bool { return newerJob(jobs[left], jobs[right]) })
	return jobs, nil
}

// Job returns one build job, or nil when it is unknown.
func (m *Manager) Job(ctx context.Context, id string) (*contracts.BuildJob, error) {
	return database.ReadProjection(ctx, m.store, func(document BuildsDocument) *contracts.BuildJob {
		job, ok := document.Jobs[id]
		if !ok {
			return nil
		}
		return &job
	})
}

// Trigger queues a build for repoID/mcpID at ref, defaulting to the
// repository's configured ref. It returns the queued job; execution continues
// in the background.
func (m *Manager) Trigger(ctx context.Context, repoID, mcpID, ref string) (*contracts.BuildJob, error) {
	return m.TriggerWithPreset(ctx, repoID, mcpID, ref, "")
}

// TriggerWithPreset queues a build with an optional server-approved PyPI source.
func (m *Manager) TriggerWithPreset(ctx context.Context, repoID, mcpID, ref, preset string) (*contracts.BuildJob, error) {
	if preset != "" {
		if _, ok := contracts.PipIndexPresetURL(preset); !ok {
			return nil, fmt.Errorf("unknown PyPI source %q", preset)
		}
	}
	if err := database.EnsureLoaded(ctx, m.store); err != nil {
		return nil, err
	}
	// `ref` is recorded verbatim, empty by default. The TypeScript trigger
	// writes `ref: ""` unconditionally and lets the resolved commit land in
	// `commit`; resolving the repository's configured ref here made the POST
	// response differ from the Node Manager's for no consumer's benefit.
	job := contracts.BuildJob{
		ID:             uuid.NewString(),
		RepoID:         repoID,
		McpID:          mcpID,
		Ref:            strings.TrimSpace(ref),
		PipIndexPreset: preset,
		Phase:          contracts.BuildQueued,
		CreatedAt:      nowISO(),
	}
	if _, err := m.mutateJob(ctx, job.ID, func(*contracts.BuildJob) (*contracts.BuildJob, error) {
		return &job, nil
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
	job, err := m.Job(ctx, id)
	if err != nil {
		return nil, err
	}
	if job == nil || !lifecycle.BuildActions(*job).Retry.Allowed {
		return nil, nil
	}
	return m.TriggerWithPreset(ctx, job.RepoID, job.McpID, job.Ref, job.PipIndexPreset)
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
