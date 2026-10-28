// Package imageref validates and pins registry manifest references.
package imageref

import (
	// OCI digest validation must not depend on hashes registered by a runtime
	// provider or a test fixture's transitive imports.
	_ "crypto/sha256"
	_ "crypto/sha512"
	"strings"

	"github.com/distribution/reference"
	digest "github.com/opencontainers/go-digest"
)

func ValidDigest(value string) bool {
	return value != "" && digest.Digest(value).Validate() == nil
}

// imageWithDigest keeps the human-facing tag on the deployment record while
// the runtime consumes an immutable registry reference when one was observed.
func WithDigest(image, value string) string {
	if !ValidDigest(value) {
		return image
	}
	named, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return image
	}
	return named.Name() + "@" + value
}

func PinnedDigest(image string) string {
	named, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return ""
	}
	if canonical, ok := named.(reference.Canonical); ok && ValidDigest(canonical.Digest().String()) {
		return canonical.Digest().String()
	}
	return ""
}

// registryImageDigest rejects bare runtime IDs: sha256 alone may be a Docker
// config digest, which cannot be pulled as a registry manifest.
func RegistryDigest(imageID, image string) string {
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
	if !ok || !ValidDigest(canonical.Digest().String()) {
		return ""
	}
	return canonical.Digest().String()
}
