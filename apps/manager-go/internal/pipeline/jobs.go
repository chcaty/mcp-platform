package pipeline

import (
	"context"
	"errors"
	"sort"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/google/uuid"
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/lifecycle"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

// List returns every pipeline, newest first.
func (m *Manager) List(ctx context.Context) ([]contracts.Pipeline, error) {
	if err := statestore.EnsureLoaded(ctx, m.store); err != nil {
		return nil, err
	}
	document := m.store.Get()
	pipelines := make([]contracts.Pipeline, 0, len(document.Pipelines))
	for _, pipeline := range document.Pipelines {
		pipelines = append(pipelines, pipeline.Pipeline)
	}
	sort.Slice(pipelines, func(left, right int) bool {
		if pipelines[left].CreatedAt != pipelines[right].CreatedAt {
			return pipelines[left].CreatedAt > pipelines[right].CreatedAt
		}
		// Deterministic tie-break: the document is a map, so equal millisecond
		// timestamps would otherwise order randomly.
		return pipelines[left].ID > pipelines[right].ID
	})
	return pipelines, nil
}

// Get returns one pipeline, or nil when it is unknown.
func (m *Manager) Get(ctx context.Context, id string) (*contracts.Pipeline, error) {
	record, err := m.record(ctx, id)
	return record.job(), err
}

func (m *Manager) record(ctx context.Context, id string) (*Record, error) {
	return statestore.ReadProjection(ctx, m.store, func(document Document) *Record {
		pipeline, ok := document.Pipelines[id]
		if !ok {
			return nil
		}
		return &pipeline
	})
}

// Trigger starts a build→deploy pipeline and returns the queued record.
func (m *Manager) Trigger(ctx context.Context, options TriggerOptions) (*contracts.Pipeline, error) {
	if err := statestore.EnsureLoaded(ctx, m.store); err != nil {
		return nil, err
	}
	pipeline := contracts.Pipeline{
		ID:             uuid.NewString(),
		BuildID:        uuid.NewString(),
		RepoID:         options.RepoID,
		McpID:          options.McpID,
		Ref:            options.Ref,
		PipIndexPreset: options.PipIndexPreset,
		DeployID:       options.DeployID,
		Resources:      options.Resources,
		EnvOverrides:   clonePipelineEnvOverrides(options.EnvOverrides),
		VolumeSizes:    clonePipelineVolumeSizes(options.VolumeSizes),
		Phase:          contracts.PipelineQueued,
		CreatedAt:      pipelineNowISO(),
	}
	return m.enqueue(ctx, pipeline, options.ExpectedTarget)
}

// Retry retries a failed or canceled pipeline from where it stopped.
//
// A failure during the deployment stage reuses the image tag the build already
// produced and skips straight back to deploying it, so a container that is
// already up is kept and only re-checked for health. A failure during the build
// stage re-runs build + deploy; the persistent BuildKit cache and the shared
// checkout make that cheap. A pipeline that is not retryable is returned as-is,
// and an unknown id returns nil.
func (m *Manager) Retry(ctx context.Context, id string) (*contracts.Pipeline, error) {
	return m.RetryForTarget(ctx, id, nil)
}

func (m *Manager) RetryForTarget(ctx context.Context, id string, expected *lifecycle.DeploymentOwner) (*contracts.Pipeline, error) {
	previous, err := m.Get(ctx, id)
	if err != nil || previous == nil {
		return previous, err
	}
	if !lifecycle.PipelineActions(*previous).Retry.Allowed {
		return previous, nil
	}
	pipeline := contracts.Pipeline{
		ID:             uuid.NewString(),
		BuildID:        uuid.NewString(),
		RepoID:         previous.RepoID,
		McpID:          previous.McpID,
		Ref:            previous.Ref,
		PipIndexPreset: previous.PipIndexPreset,
		DeployID:       previous.DeployID,
		Resources:      previous.Resources,
		EnvOverrides:   clonePipelineEnvOverrides(previous.EnvOverrides),
		VolumeSizes:    clonePipelineVolumeSizes(previous.VolumeSizes),
		Phase:          contracts.PipelineQueued,
		CreatedAt:      pipelineNowISO(),
	}
	// A tag means the image was built and pushed before the failure; resume from
	// the deployment stage instead of rebuilding it. Keep the previous build id
	// so the console can still link the original build log.
	if previous.Tag != "" {
		pipeline.Tag = previous.Tag
		pipeline.BuildID = previous.BuildID
	} else if previous.BuildID != "" && !plumbing.IsHash(previous.Ref) {
		if m.builds == nil {
			return nil, errors.New("cannot resolve the original build: build manager unavailable")
		}
		child, err := m.builds.Job(ctx, previous.BuildID)
		if err != nil {
			return nil, err
		}
		if child != nil {
			if !ownsChild(*previous, child) {
				return nil, errChildMismatch
			}
			pipeline.Ref, err = lifecycle.BuildRetryRef(*child)
			if err != nil {
				return nil, err
			}
		}
	}
	return m.enqueue(ctx, pipeline, expected)
}

func (m *Manager) enqueue(ctx context.Context, pipeline contracts.Pipeline, expected *lifecycle.DeploymentOwner) (*contracts.Pipeline, error) {
	saved, err := m.mutate(ctx, pipeline.ID, func(*Record) (*Record, error) { return &Record{Pipeline: pipeline, ExpectedTarget: expected}, nil })
	if err != nil {
		return nil, err
	}
	m.queue.Enqueue(saved.ID)
	return saved.job(), nil
}

// clonePipelineEnvOverrides copies an override map so a caller cannot mutate the
// persisted pipeline through the value it passed in (the TS structuredClone).
func clonePipelineEnvOverrides(overrides contracts.DeploymentEnvOverrides) contracts.DeploymentEnvOverrides {
	if overrides == nil {
		return nil
	}
	cloned := make(contracts.DeploymentEnvOverrides, len(overrides))
	for name, override := range overrides {
		cloned[name] = override
	}
	return cloned
}

// clonePipelineVolumeSizes copies a PVC size override map for the same reason.
func clonePipelineVolumeSizes(sizes contracts.DeploymentVolumeSizes) contracts.DeploymentVolumeSizes {
	if sizes == nil {
		return nil
	}
	cloned := make(contracts.DeploymentVolumeSizes, len(sizes))
	for name, size := range sizes {
		cloned[name] = size
	}
	return cloned
}
