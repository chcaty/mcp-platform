package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/lifecycle"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

var errChildMismatch = errors.New("child build does not match the pipeline request")
var artifactDigestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

func ownsChild(p contracts.Pipeline, job *contracts.BuildJob) bool {
	return job != nil && job.ID == p.BuildID && job.RepoID == p.RepoID && job.McpID == p.McpID &&
		job.Ref == strings.TrimSpace(p.Ref) && job.PipIndexPreset == p.PipIndexPreset
}

func completedArtifact(p contracts.Pipeline, job *contracts.BuildJob) bool {
	return ownsChild(p, job) && job.Phase == contracts.BuildDone && job.Tag != "" &&
		artifactDigestPattern.MatchString(job.Digest) && job.Manifest != nil &&
		job.Manifest.RepoID == p.RepoID && job.Manifest.ID == p.McpID && job.Commit != "" &&
		job.Manifest.Commit == job.Commit && job.ImageRepository != "" && job.Manifest.ImageRepository == job.ImageRepository
}

// recoverChildren runs before the build manager's recovery is allowed to start
// work. Interrupted/failed/canceled parents cannot leave queued children running
// independently. A completed child at the build→deploy boundary is retained.
func (m *Manager) recoverChildren(ctx context.Context) (map[string]contracts.BuildJob, error) {
	parents, err := statestore.ReadProjection(ctx, m.store, func(d Document) []contracts.Pipeline {
		var parents []contracts.Pipeline
		for _, p := range d.Pipelines {
			if p.BuildID != "" && p.Tag == "" && (p.Phase == contracts.PipelineBuilding || p.Phase == contracts.PipelineFailed || p.Phase == contracts.PipelineCanceled || p.Phase == contracts.PipelineCanceling || p.Phase == contracts.PipelineFailing) {
				parents = append(parents, p.Pipeline)
			}
		}
		return parents
	})
	if err != nil {
		return nil, err
	}
	artifacts := make(map[string]contracts.BuildJob)
	for _, p := range parents {
		if m.builds == nil {
			return nil, fmt.Errorf("recover pipeline child: build manager is unavailable")
		}
		job, err := m.builds.Job(ctx, p.BuildID)
		if err != nil {
			return nil, fmt.Errorf("load pipeline child: %w", err)
		}
		if job == nil {
			continue
		}
		if !ownsChild(p, job) {
			slog.Warn("skip foreign pipeline child during recovery", "pipelineId", p.ID)
			continue
		}
		if completedArtifact(p, job) {
			artifacts[p.ID] = *job
			continue
		}
		switch job.Phase {
		case contracts.BuildQueued, contracts.BuildCloning, contracts.BuildBuilding, contracts.BuildPushing, contracts.BuildCanceling:
			if _, err := m.builds.Cancel(ctx, p.BuildID); err != nil && !errors.Is(err, lifecycle.ErrNotCancelable) {
				return nil, fmt.Errorf("cancel interrupted pipeline child: %w", err)
			}
		}
	}
	return artifacts, nil
}
