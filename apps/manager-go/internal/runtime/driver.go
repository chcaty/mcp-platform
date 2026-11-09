// Package runtime defines the Manager-side execution port: the Driver
// interface every runtime provider implements, plus the shared deploy types.
package runtime

import (
	"context"
	"os"
	"strconv"
	"strings"

	"github.com/mcp-platform/contracts"
)

// Status is the observed state of one instance. "missing" means the
// instance is not present at all (removed out of band).
type Status string

const (
	StatusStarting  Status = "starting"
	StatusHealthy   Status = "healthy"
	StatusUnhealthy Status = "unhealthy"
	StatusError     Status = "error"
	StatusMissing   Status = "missing"
)

// DeployInput describes one deploy request. Mirrors RuntimeDeployInput.
type DeployInput struct {
	ID                string
	Image             string
	Runtime           contracts.McpRuntimeSpec
	Network           string
	Namespace         string
	OnLog             func(line string)
	Resume            bool
	ResumeContainerID string
	ConfigRevision    string
}

// DeployResult is the outcome of a successful deploy.
type DeployResult struct {
	ContainerID string
	InternalURL string
	// Digest is a verified registry manifest digest, never a Docker config ID.
	// It is optional for older runtimes and heterogeneous unpinned replicas.
	Digest string
}

// Observation is a coherent read of an instance. A non-nil error means
// unknown, never missing. Empty Pods on a successful read means no replicas.
type Observation struct {
	Status      Status
	ContainerID string
	InternalURL string
	Pods        []contracts.DeploymentPod
	// Image and ConfigRevision identify the observed runtime when supported.
	Image          string
	ConfigRevision string
}

// Observer is an optional extension for drivers that can restore runtime
// identity as well as status. Driver remains compatible with existing providers.
type Observer interface {
	Observe(context.Context, string, contracts.McpRuntimeSpec) (Observation, error)
}

// LogsOptions selects which logs to read.
type LogsOptions struct {
	Lines int
	Since string
}

// LogsResult carries the log lines and whether the instance is missing.
type LogsResult struct {
	Lines   []string
	Missing bool
}

// RemoveOptions describes one teardown request. The zero value is the default
// teardown: the instance goes away, its persistent storage stays.
type RemoveOptions struct {
	// PurgeStorage additionally deletes the persistent storage backing the
	// instance: Kubernetes PVCs and Docker named volumes. Destructive and
	// irreversible — a later deploy of the same id starts from empty storage. It
	// is deliberately never implied by dropping the state record, because the
	// volumes a stopped instance keeps are what let it come back with its data.
	PurgeStorage bool
	// Volumes are the volume names declared by the runtime spec the instance was
	// deployed with. Docker names its volumes `mcp-<id>-<volume>` and cannot
	// discover them by label, so it needs the list; the Kubernetes driver
	// deletes by instance label and ignores it.
	Volumes []string
}

// Driver is the Manager-side execution port. Mirrors RuntimeDriver.
type Driver interface {
	// Kind is "docker" or "kubernetes".
	Kind() string
	Deploy(ctx context.Context, input DeployInput) (DeployResult, error)
	Remove(ctx context.Context, id string, options RemoveOptions) error
	Status(ctx context.Context, id string) (Status, error)
	Logs(ctx context.Context, id string, options LogsOptions) (LogsResult, error)
	// ListPods enumerates the directly addressable replicas of an instance so
	// the Manager can publish a name → URL mapping. A driver that cannot
	// enumerate replicas returns an empty slice. Errors mean unknown; a successful
	// empty result authoritatively clears the previously observed replica set.
	ListPods(ctx context.Context, id string, spec contracts.McpRuntimeSpec) ([]contracts.DeploymentPod, error)
}

// GatewayPath returns the MCP path the Gateway should use for this runtime.
// A multi-endpoint manifest publishes the container base URL instead, so the
// path is empty. Mirrors runtimeGatewayPath.
func GatewayPath(spec contracts.McpRuntimeSpec) string {
	if len(spec.Endpoints) > 0 {
		return ""
	}
	if spec.McpPath != "" {
		return spec.McpPath
	}
	return "/mcp"
}

// DefaultDeployResources mirrors defaultDeployResources.
func DefaultDeployResources() contracts.McpDockerResources {
	cpus := 1.0
	if raw := os.Getenv("MCP_DEFAULT_CPU"); raw != "" {
		if parsed, err := strconv.ParseFloat(raw, 64); err == nil {
			cpus = parsed
		}
	}
	if !(cpus > 0) {
		cpus = 1
	}
	memory := "512m"
	if configured := strings.TrimSpace(os.Getenv("MCP_DEFAULT_MEMORY")); configured != "" && memoryPattern(configured) {
		memory = strings.ToLower(configured)
	}
	return contracts.McpDockerResources{CPUs: cpus, Memory: memory}
}

func memoryPattern(value string) bool {
	if value == "" {
		return false
	}
	last := value[len(value)-1]
	switch last {
	case 'k', 'K', 'm', 'M', 'g', 'G':
		return isDecimal(value[:len(value)-1])
	}
	return false
}

func isDecimal(value string) bool {
	if value == "" {
		return false
	}
	dotSeen := false
	for _, r := range value {
		switch {
		case r >= '0' && r <= '9':
		case r == '.' && !dotSeen:
			dotSeen = true
		default:
			return false
		}
	}
	return true
}
