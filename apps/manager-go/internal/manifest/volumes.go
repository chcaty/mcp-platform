package manifest

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/mcp-platform/contracts"
	"k8s.io/apimachinery/pkg/api/resource"
)

// zeroStorageQuantity reports whether a value that already matched
// storageQuantityPattern denotes zero bytes. The pattern admits `0`, `0.0` and
// `0Gi` because all three are syntactically valid quantities, but zero is not a
// size: the Kubernetes driver copies the value straight into a PVC storage
// request, so a zero request would only fail much later, at provisioning, long
// after the scan that should have rejected it.
//
// ParseQuantity is the authority on suffix arithmetic (`1Gi` = 2^30 bytes,
// `0.5Gi` = 536870912 bytes), so the zero test does not have to re-derive it;
// the regexp above stays the fast reject for anything that is not a quantity.
func zeroStorageQuantity(size string) bool {
	quantity, err := resource.ParseQuantity(size)
	if err != nil {
		// Unreachable for a string the pattern accepted. An unparsable quantity
		// must never be treated as a usable size, so it is rejected the same way.
		return true
	}
	return quantity.IsZero()
}

// normalizeVolumeSpec parses one `runtime.docker.volumes` entry. Two forms are
// accepted and both normalize to a sized-capable spec:
//
//	data: /var/lib/mcp                    # original form: the mount path
//	data: { path: /var/lib/mcp, size: 10Gi }
//
// The parsed form is what the drivers consume, so a legacy declaration and a
// sized one differ only by the size the platform later applies.
func normalizeVolumeSpec(value any, issuePath string, issues *[]Issue) (contracts.McpVolumeSpec, bool) {
	if path, isString := value.(string); isString {
		if !strings.HasPrefix(path, "/") {
			*issues = append(*issues, Issue{
				Path:    issuePath,
				Message: "volume target must be an absolute container path",
			})
			return contracts.McpVolumeSpec{}, false
		}
		return contracts.NewVolumeSpec(path), true
	}
	object, ok := asRecord(value, issuePath, issues)
	if !ok {
		return contracts.McpVolumeSpec{}, false
	}
	path, ok := object["path"].(string)
	if !ok || !strings.HasPrefix(path, "/") {
		*issues = append(*issues, Issue{
			Path:    issuePath,
			Message: "volume target must be an absolute container path",
		})
		return contracts.McpVolumeSpec{}, false
	}
	raw, present := object["size"]
	if !present {
		return contracts.NewVolumeSpec(path), true
	}
	size, isString := raw.(string)
	if !isString {
		*issues = append(*issues, Issue{
			Path:    issuePath + ".size",
			Message: `volume size must look like "1Gi", "500Mi" or "2G"`,
		})
		return contracts.McpVolumeSpec{}, false
	}
	size = strings.TrimSpace(size)
	if !storageQuantityPattern.MatchString(size) {
		*issues = append(*issues, Issue{
			Path:    issuePath + ".size",
			Message: `volume size must look like "1Gi", "500Mi" or "2G"`,
		})
		return contracts.McpVolumeSpec{}, false
	}
	if zeroStorageQuantity(size) {
		*issues = append(*issues, Issue{
			Path:    issuePath + ".size",
			Message: fmt.Sprintf("volume size must be greater than zero, got %q", size),
		})
		return contracts.McpVolumeSpec{}, false
	}
	return contracts.McpVolumeSpec{Path: path, Size: size}, true
}

// NormalizeVolumeSizes validates a deploy-time PVC size override that did not
// come from `mcp.yaml`. The management API accepts `volumeSizes` on deploy and
// pipeline requests, and the Kubernetes driver turns each value into a PVC
// storage request, so it is checked here with exactly the syntax the manifest
// parser accepts. A returned error is a client error: the caller rejects the
// request with a 400, the same contract as NormalizeDockerResources.
//
// A nil map means "no override declared"; the second result is a human-readable
// reason when the value cannot be used at all.
func NormalizeVolumeSizes(value any) (contracts.DeploymentVolumeSizes, string) {
	if value == nil {
		return nil, ""
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, "volumeSizes must be an object"
	}
	sizes := make(contracts.DeploymentVolumeSizes, len(object))
	for _, name := range slices.Sorted(maps.Keys(object)) {
		if !volumeNamePattern.MatchString(name) {
			return nil, fmt.Sprintf("invalid volume name %q", name)
		}
		size, isString := object[name].(string)
		if !isString {
			return nil, fmt.Sprintf("volumeSizes.%s must look like \"1Gi\", \"500Mi\" or \"2G\"", name)
		}
		trimmed := strings.TrimSpace(size)
		if !storageQuantityPattern.MatchString(trimmed) {
			return nil, fmt.Sprintf("volumeSizes.%s must look like \"1Gi\", \"500Mi\" or \"2G\"", name)
		}
		if zeroStorageQuantity(trimmed) {
			return nil, fmt.Sprintf("volumeSizes.%s must be greater than zero, got %q", name, trimmed)
		}
		sizes[name] = trimmed
	}
	if len(sizes) == 0 {
		return nil, ""
	}
	return sizes, ""
}
