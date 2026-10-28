// Package manifest decodes and validates MCP source manifests without file-system access.
package manifest

import (
	"fmt"
	"regexp"

	"github.com/mcp-platform/contracts"
)

// IDPattern is the allowed MCP and endpoint identifier syntax.
const IDPattern = `^[a-zA-Z0-9][a-zA-Z0-9_-]*$`

const (
	// DefaultBuildContext is relative to the MCP directory.
	DefaultBuildContext = "."
	// DefaultDockerfile is relative to the build context.
	DefaultDockerfile  = "Dockerfile"
	defaultRuntimePort = 8080
	defaultHealthPath  = "/health"
	defaultMcpPath     = "/mcp"
)

var (
	mcpIDPattern        = regexp.MustCompile(IDPattern)
	envKeyPattern       = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	imageTagPattern     = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)
	labelKeyPattern     = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9._-]*[a-zA-Z0-9])?$`)
	volumeNamePattern   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
	dockerMemoryPattern = regexp.MustCompile(`(?i)^\d+(?:\.\d+)?[kmgtp]?b?$`)
	// storageQuantityPattern is the Kubernetes storage quantity accepted for a
	// declared PVC size: a plain byte count, or a number with a decimal (`k`,
	// `M`, `G`, …) or binary (`Ki`, `Mi`, `Gi`, …) suffix. Deliberately narrower
	// than Kubernetes' own resource.ParseQuantity — no exponent form — so a typo
	// is reported at scan time instead of failing the later apply.
	storageQuantityPattern = regexp.MustCompile(`^\d+(?:\.\d+)?(?:Ki|Mi|Gi|Ti|Pi|Ei|k|M|G|T|P|E)?$`)
)

// DefaultBuild supplies build settings for manifests with omitted fields.
func DefaultBuild() contracts.McpBuildSpec {
	return contracts.McpBuildSpec{Context: DefaultBuildContext, Dockerfile: DefaultDockerfile}
}

// DefaultRuntime supplies runtime settings for manifests with omitted fields.
func DefaultRuntime() contracts.McpRuntimeSpec {
	return contracts.McpRuntimeSpec{Port: defaultRuntimePort, HealthPath: defaultHealthPath, McpPath: defaultMcpPath}
}

// FormatIssue renders a field finding with its source file name.
func FormatIssue(manifestName string, item Issue) string {
	if item.Path == "" || item.Path == "$" {
		return fmt.Sprintf("%s: %s", manifestName, item.Message)
	}
	return fmt.Sprintf("%s: %s: %s", manifestName, item.Path, item.Message)
}
