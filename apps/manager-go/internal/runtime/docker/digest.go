package docker

import (
	"context"

	"github.com/mcp-platform/manager/internal/foundation/imageref"
)

// deployedImageDigest resolves the actual container image, never a potentially
// moved tag. A config ID is useful for inspecting the image but not for pulling.
func (d *Driver) deployedImageDigest(ctx context.Context, containerID, image string) string {
	if pinned := imageref.PinnedDigest(image); pinned != "" {
		return pinned
	}
	info, err := d.inspect(ctx, containerID)
	if err != nil {
		return ""
	}
	if descriptor := info.ImageManifestDescriptor; descriptor != nil && imageref.ValidDigest(descriptor.Digest.String()) {
		return descriptor.Digest.String()
	}
	if info.Image == "" {
		return ""
	}
	inspected, err := d.client.ImageInspect(ctx, info.Image)
	if err != nil {
		return ""
	}
	found := ""
	for _, ref := range inspected.RepoDigests {
		if value := imageref.RegistryDigest(ref, image); value != "" {
			if found != "" && found != value {
				return ""
			}
			found = value
		}
	}
	return found
}
