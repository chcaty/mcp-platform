package lifecycle

import (
	"errors"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/mcp-platform/contracts"
)

// BuildRetryRef pins a retry to its requested SHA or to the commit resolved
// before failure. A build that never resolved a commit retries its original ref.
func BuildRetryRef(job contracts.BuildJob) (string, error) {
	if plumbing.IsHash(job.Ref) {
		return job.Ref, nil
	}
	commit := job.Commit
	if commit == "" && job.Manifest != nil {
		if job.Manifest.RepoID != job.RepoID || job.Manifest.ID != job.McpID {
			return "", errors.New("original build manifest belongs to a different repository MCP")
		}
		commit = job.Manifest.Commit
	}
	if commit == "" {
		return job.Ref, nil
	}
	if !plumbing.IsHash(commit) {
		return "", errors.New("cannot retry a build with an invalid recorded commit")
	}
	return commit, nil
}
