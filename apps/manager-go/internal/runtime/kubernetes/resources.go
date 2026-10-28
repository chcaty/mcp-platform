package kubernetes

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/mcp-platform/contracts"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

// --- Resource translation ---

// Docker `--memory` syntax: binary suffix (b/k/m/g/t/p), optional "b".
var dockerMemoryPattern = regexp.MustCompile(`^(\d+(?:\.\d+)?)([kmgtp]?)(b?)$`)

// Kubernetes quantity, e.g. "512Mi", "1G", "129e6".
var kubernetesQuantityPattern = regexp.MustCompile(`^[+-]?\d+(?:\.\d+)?(?:[eE][+-]?\d+|[numkKMGTP]i?)?$`)

// dockerMemoryScale maps a Docker binary suffix onto its byte multiplier.
var dockerMemoryScale = map[string]float64{
	"":  1,
	"k": 1024,
	"m": 1024 * 1024,
	"g": 1024 * 1024 * 1024,
	"t": 1024 * 1024 * 1024 * 1024,
	"p": 1024 * 1024 * 1024 * 1024 * 1024,
}

// binarySuffix maps a Docker suffix onto its Kubernetes binary suffix.
var binarySuffix = map[string]string{
	"k": "Ki", "m": "Mi", "g": "Gi", "t": "Ti", "p": "Pi",
}

// maxSafeInteger is JavaScript's Number.MAX_SAFE_INTEGER, the largest byte count
// this translation emits exactly.
const maxSafeInteger = float64(1<<53 - 1)

// toKubernetesMemory translates a Docker-style memory value ("512m", "2g",
// "1.5g", "512mb") into a Kubernetes quantity ("512Mi", "2Gi", "1610612736").
//
// Docker's suffixes are binary multiples of bytes (k = 1024, m = 1024²,
// g = 1024³), while Kubernetes reads a bare "m" as *milli*: emitting "512m"
// verbatim sets the Pod's memory limit to 1 byte, so the container is killed or
// cannot even have its projected service-account token written, and every
// rollout dies.
//
// Values that are already Kubernetes quantities ("512Mi", "1G", "129e6") pass
// through unchanged. Anything else is rejected instead of being emitted
// verbatim, because an unparseable quantity only fails later inside the API
// server with a much less useful message.
func toKubernetesMemory(value string) (string, error) {
	text := strings.TrimSpace(value)
	if match := dockerMemoryPattern.FindStringSubmatch(strings.ToLower(text)); match != nil {
		amount, err := strconv.ParseFloat(match[1], 64)
		if err != nil {
			return "", fmt.Errorf("memory value %q is not a valid amount", value)
		}
		suffix := match[2]
		bytes := amount * dockerMemoryScale[suffix]
		// Guard against overflow before formatting: an exponential notation is
		// not a valid quantity.
		if math.IsNaN(bytes) || math.IsInf(bytes, 0) || bytes < 1 || bytes > maxSafeInteger {
			return "", fmt.Errorf("memory value %q is outside the supported range (1 to %d bytes)", value, int64(maxSafeInteger))
		}
		// An integer amount keeps the readable binary suffix; a fractional one
		// ("1.5g") cannot carry a suffix, so emit the exact byte count instead.
		if suffix != "" && amount == math.Trunc(amount) {
			return fmt.Sprintf("%d%s", int64(amount), binarySuffix[suffix]), nil
		}
		return strconv.FormatFloat(math.Ceil(bytes), 'f', -1, 64), nil
	}
	if kubernetesQuantityPattern.MatchString(text) {
		return text, nil
	}
	return "", fmt.Errorf("memory value %q is neither Docker syntax (\"512m\", \"2g\", \"512mb\") nor a Kubernetes quantity (\"512Mi\")", value)
}

// k8sResourceRequirements renders a container's limits (and the auto-reserved
// CPU request) from the manifest's Docker-style resources.
//
// A CPU-utilization HPA target is computed against the container's CPU
// *request*; with only a limit set, the HPA reports <unknown> forever and never
// scales. Auto-reserving the declared limit keeps the opt-in honest, at the
// cost of guaranteeing that much CPU, so maxReplicas × cpus has to fit the
// cluster.
func k8sResourceRequirements(resources *contracts.McpDockerResources, reserveCPU bool) (*corev1.ResourceRequirements, error) {
	if resources == nil {
		return nil, nil
	}
	limits := corev1.ResourceList{}
	if resources.CPUs != 0 {
		quantity, err := resource.ParseQuantity(strconv.FormatFloat(resources.CPUs, 'f', -1, 64))
		if err != nil {
			return nil, fmt.Errorf("cpu value %v is not a valid Kubernetes quantity: %w", resources.CPUs, err)
		}
		limits[corev1.ResourceCPU] = quantity
	}
	if resources.Memory != "" {
		memory, err := toKubernetesMemory(resources.Memory)
		if err != nil {
			return nil, err
		}
		quantity, err := resource.ParseQuantity(memory)
		if err != nil {
			return nil, fmt.Errorf("memory value %q is not a valid Kubernetes quantity: %w", memory, err)
		}
		limits[corev1.ResourceMemory] = quantity
	}
	if len(limits) == 0 {
		return nil, nil
	}
	requirements := &corev1.ResourceRequirements{Limits: limits}
	if reserveCPU {
		if cpu, ok := limits[corev1.ResourceCPU]; ok {
			requirements.Requests = corev1.ResourceList{corev1.ResourceCPU: cpu}
		}
	}
	return requirements, nil
}

// quantityPointer parses a quantity, falling back to a safe value rather than
// panicking on input this driver generated itself.
func quantityPointer(value string) *resource.Quantity {
	quantity, err := resource.ParseQuantity(value)
	if err != nil {
		quantity = *resource.NewQuantity(1, resource.DecimalSI)
	}
	return &quantity
}

// storageQuantity parses a PVC storage request. The value is validated when the
// driver is constructed, so the fallback is only a safety net.
func storageQuantity(value string) resource.Quantity {
	quantity, err := resource.ParseQuantity(value)
	if err != nil {
		quantity = resource.MustParse(defaultPVCStorage)
	}
	return quantity
}

// formatFloat renders a float without an exponent and without a trailing ".0".
func formatFloat(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}
