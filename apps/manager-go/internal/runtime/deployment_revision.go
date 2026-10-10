package runtime

import (
	"strings"

	"github.com/distribution/reference"
	"github.com/mcp-platform/contracts"
	digest "github.com/opencontainers/go-digest"
)

// revisionFor uses persisted, unresolved configuration. Secret values are only
// resolved in deployRecorded and are never copied into revision history.
func revisionFor(deployment contracts.Deployment) *contracts.DeploymentRevision {
	if deployment.Image == "" || deployment.Runtime == nil {
		return nil
	}
	return &contracts.DeploymentRevision{
		RepoID: deployment.RepoID, McpID: deployment.McpID, Image: deployment.Image,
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

func validManifestDigest(value string) bool {
	return value != "" && digest.Digest(value).Validate() == nil
}

// imageWithDigest keeps the human-facing tag on the deployment record while
// the runtime consumes an immutable registry reference when one was observed.
func imageWithDigest(image, value string) string {
	if !validManifestDigest(value) {
		return image
	}
	named, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return image
	}
	return named.Name() + "@" + value
}

func pinnedImageDigest(image string) string {
	named, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return ""
	}
	if canonical, ok := named.(reference.Canonical); ok && validManifestDigest(canonical.Digest().String()) {
		return canonical.Digest().String()
	}
	return ""
}

// registryImageDigest rejects bare runtime IDs: sha256 alone may be a Docker
// config digest, which cannot be pulled as a registry manifest.
func registryImageDigest(imageID, image string) string {
	if _, suffix, ok := strings.Cut(imageID, "://"); ok {
		imageID = suffix
	}
	actual, err := reference.ParseNormalizedNamed(imageID)
	if err != nil {
		return ""
	}
	desired, err := reference.ParseNormalizedNamed(image)
	if err != nil || actual.Name() != desired.Name() {
		return ""
	}
	canonical, ok := actual.(reference.Canonical)
	if !ok || !validManifestDigest(canonical.Digest().String()) {
		return ""
	}
	return canonical.Digest().String()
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
