package build

import (
	"context"

	"github.com/distribution/reference"
	"github.com/mcp-platform/contracts"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
	digest "github.com/opencontainers/go-digest"
)

// RepositoryBuilds keeps only the records needed by the repository overview.
// Its size follows the service/instance count rather than the history length.
type RepositoryBuilds struct {
	Count    int
	Active   bool
	Latest   map[string]contracts.BuildJob
	Current  map[string]contracts.BuildJob
	Deployed map[string]contracts.BuildJob
}

// CompareSource uses MCP content identity. A different repository commit alone
// cannot establish whether this MCP changed; older records remain unknown.
func CompareSource(mcp *contracts.CatalogMcp, job *contracts.BuildJob) string {
	if mcp == nil || job == nil || job.Phase != contracts.BuildDone {
		return "unknown"
	}
	if mcp.SourceRevision != "" && job.SourceRevision != "" {
		if mcp.SourceRevision == job.SourceRevision {
			return "current"
		}
		return "outdated"
	}
	if mcp.Commit != "" && mcp.Commit == job.Commit {
		return "current"
	}
	return "unknown"
}

type artifactKey struct{ mcpID, repository, digest string }

func imageArtifact(mcpID, image, value string) (artifactKey, bool) {
	named, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return artifactKey{}, false
	}
	if canonical, ok := named.(reference.Canonical); ok {
		if value != "" && value != canonical.Digest().String() {
			return artifactKey{}, false
		}
		value = canonical.Digest().String()
	}
	if value == "" || digest.Digest(value).Validate() != nil {
		return artifactKey{}, false
	}
	return artifactKey{mcpID, named.Name(), value}, true
}

// RepositorySummary folds the complete authorized history in one projection.
// Only immutable image identity can link a deployment back to a build; mutable
// tags and manifest commits by themselves are insufficient provenance.
func (m *Manager) RepositorySummary(ctx context.Context, repoID string, mcps []contracts.CatalogMcp, deployments []contracts.Deployment, allow func(string) bool) (RepositoryBuilds, error) {
	sources := make(map[string]contracts.CatalogMcp, len(mcps))
	for _, mcp := range mcps {
		sources[mcp.ID] = mcp
	}
	images := make(map[artifactKey][]contracts.Deployment, len(deployments))
	for _, deployment := range deployments {
		if deployment.RepoID != repoID || allow != nil && !allow(deployment.McpID) {
			continue
		}
		if key, ok := imageArtifact(deployment.McpID, deployment.Image, deployment.Digest); ok {
			images[key] = append(images[key], deployment)
		}
	}
	return statestore.ReadProjection(ctx, m.store, func(document Document) RepositoryBuilds {
		summary := RepositoryBuilds{Latest: map[string]contracts.BuildJob{}, Current: map[string]contracts.BuildJob{}, Deployed: map[string]contracts.BuildJob{}}
		for _, job := range document.Jobs {
			if job.RepoID != repoID || allow != nil && !allow(job.McpID) {
				continue
			}
			summary.Count++
			switch job.Phase {
			case contracts.BuildQueued, contracts.BuildCloning, contracts.BuildBuilding, contracts.BuildPushing, contracts.BuildCanceling:
				summary.Active = true
			}
			if previous, ok := summary.Latest[job.McpID]; !ok || newerJob(job, previous) {
				summary.Latest[job.McpID] = job
			}
			mcp, known := sources[job.McpID]
			if known && CompareSource(&mcp, &job) == "current" {
				if previous, ok := summary.Current[job.McpID]; !ok || newerJob(job, previous) {
					summary.Current[job.McpID] = job
				}
			}
			if job.Phase != contracts.BuildDone || len(images) == 0 {
				continue
			}
			key, ok := imageArtifact(job.McpID, job.ImageRepository, job.Digest)
			if !ok {
				continue
			}
			for _, deployment := range images[key] {
				if deployment.ManifestCommit != "" && deployment.ManifestCommit != job.Commit {
					continue
				}
				if previous, ok := summary.Deployed[deployment.ID]; !ok || newerJob(job, previous) {
					summary.Deployed[deployment.ID] = job
				}
			}
		}
		return summary
	})
}
