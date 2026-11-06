package lifecycle

import (
	"strings"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/imageref"
)

// HasBuildArtifact reports whether a completed job identifies both an immutable
// registry image and its matching manifest. Older jobs may record the source
// commit only on the manifest.
func HasBuildArtifact(job *contracts.BuildJob) bool {
	if job == nil || job.Phase != contracts.BuildDone || job.Tag == "" || !imageref.ValidDigest(job.Digest) {
		return false
	}
	manifest := job.Manifest
	return manifest != nil && manifest.Commit != "" && (job.Commit == "" || strings.EqualFold(job.Commit, manifest.Commit)) &&
		(!plumbing.IsHash(job.Ref) || strings.EqualFold(job.Ref, manifest.Commit)) &&
		job.RepoID != "" && manifest.RepoID == job.RepoID && job.McpID != "" && manifest.ID == job.McpID &&
		job.ImageRepository != "" && manifest.ImageRepository == job.ImageRepository
}
