package deploy

import (
	"github.com/mcp-platform/contracts"
)

// revisionFor uses persisted, unresolved configuration. Secret values are only
// resolved in deployRecorded and are never copied into revision history.
func revisionFor(deployment contracts.Deployment) *contracts.DeploymentRevision {
	if deployment.Image == "" || deployment.Runtime == nil {
		return nil
	}
	return &contracts.DeploymentRevision{
		RepoID: deployment.RepoID, McpID: deployment.McpID, ReleaseID: deployment.ReleaseID, Image: deployment.Image,
		Digest: deployment.Digest, ManifestCommit: deployment.ManifestCommit,
		Runtime: deployment.Runtime, EnvOverrides: deployment.EnvOverrides, Endpoints: deployment.Endpoints,
	}
}

// A second failed attempt must not discard the last recorded rollback target.
func rollbackRevisionFor(deployment contracts.Deployment) *contracts.DeploymentRevision {
	if (deployment.State == contracts.DeploymentError || deployment.State == contracts.DeploymentStarting) && deployment.PreviousRevision != nil {
		return deployment.PreviousRevision
	}
	return revisionFor(deployment)
}

// Previous configuration belongs to the same service authorization boundary.
// Clear the legacy image too: otherwise discarding identity evidence would
// allow the image-only fallback to resurrect another service's old image.
func sanitizeDeploymentRevision(deployment contracts.Deployment) contracts.Deployment {
	previous := deployment.PreviousRevision
	if previous != nil && (previous.RepoID != deployment.RepoID || previous.McpID != deployment.McpID) {
		deployment.PreviousRevision = nil
		deployment.PreviousImage = ""
	}
	return deployment
}
