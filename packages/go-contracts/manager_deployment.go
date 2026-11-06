package contracts

// --- Deployment ---

// DeploymentState is the lifecycle state of a deployed MCP instance.
type DeploymentState string

const (
	DeploymentStarting  DeploymentState = "starting"
	DeploymentHealthy   DeploymentState = "healthy"
	DeploymentUnhealthy DeploymentState = "unhealthy"
	DeploymentStopped   DeploymentState = "stopped"
	DeploymentError     DeploymentState = "error"
)

// McpPodStatus mirrors the TS McpPodStatus.
type McpPodStatus string

const (
	PodStatusReady       McpPodStatus = "ready"
	PodStatusDraining    McpPodStatus = "draining"
	PodStatusTerminating McpPodStatus = "terminating"
)

// DeploymentPod is one directly addressable runtime replica.
type DeploymentPod struct {
	PodID  string       `json:"podId"`
	URL    string       `json:"url"`
	Status McpPodStatus `json:"status"`
}

// DeploymentRevision is the unresolved runtime configuration of an earlier
// deployment. It has no recursive history and never contains resolved secrets.
// ManifestCommit identifies the manifest checkout, not a mutable tag's build.
type DeploymentRevision struct {
	RepoID         string                 `json:"repoId"`
	McpID          string                 `json:"mcpId"`
	ReleaseID      string                 `json:"releaseId,omitempty"` // Historical market release, retained on replay.
	Image          string                 `json:"image"`
	Digest         string                 `json:"digest,omitempty"`
	ManifestCommit string                 `json:"manifestCommit,omitempty"`
	Runtime        *McpRuntimeSpec        `json:"runtime,omitempty"`
	EnvOverrides   DeploymentEnvOverrides `json:"envOverrides,omitempty"`
	Endpoints      []McpEndpoint          `json:"endpoints,omitempty"`
}

// DeploymentVerification records the Gateway's connection and capability check
// after a healthy deployment is published.
type DeploymentVerification struct {
	Status    string                           `json:"status"`
	CheckedAt string                           `json:"checkedAt"`
	Endpoints []DeploymentVerificationEndpoint `json:"endpoints"`
}

type DeploymentVerificationEndpoint struct {
	ServerID  string `json:"serverId"`
	Status    string `json:"status"`
	Tools     int    `json:"tools"`
	Resources int    `json:"resources"`
	Prompts   int    `json:"prompts"`
	Error     string `json:"error,omitempty"`
}

// Deployment mirrors the TS Deployment record.
type Deployment struct {
	ID               string                  `json:"id"`
	RepoID           string                  `json:"repoId"`
	McpID            string                  `json:"mcpId"`
	ReleaseID        string                  `json:"releaseId,omitempty"` // Historical market release, retained on replay.
	Image            string                  `json:"image"`
	Digest           string                  `json:"digest,omitempty"`
	ManifestCommit   string                  `json:"manifestCommit,omitempty"`
	PreviousRevision *DeploymentRevision     `json:"previousRevision,omitempty"`
	Driver           string                  `json:"driver"` // "docker" | "kubernetes"
	Namespace        string                  `json:"namespace,omitempty"`
	State            DeploymentState         `json:"state"`
	InternalURL      string                  `json:"internalUrl,omitempty"`
	ContainerID      string                  `json:"containerId,omitempty"`
	DeployedAt       string                  `json:"deployedAt,omitempty"`
	UpdatedAt        string                  `json:"updatedAt,omitempty"`
	Error            string                  `json:"error,omitempty"`
	Verification     *DeploymentVerification `json:"verification,omitempty"`
	PreviousImage    string                  `json:"previousImage,omitempty"`
	Runtime          *McpRuntimeSpec         `json:"runtime,omitempty"`
	EnvOverrides     DeploymentEnvOverrides  `json:"envOverrides,omitempty"`
	Endpoints        []McpEndpoint           `json:"endpoints,omitempty"`
	Pods             []DeploymentPod         `json:"pods,omitempty"`
}

// SharedEndpoints reports whether the deployment backs several gateway servers.
func (d *Deployment) SharedEndpoints() bool { return d != nil && len(d.Endpoints) > 1 }

// --- Local runtime configuration ---

// LocalRuntimeConfig is the Manager-side runtime configuration of a locally
// supervised source MCP.
type LocalRuntimeConfig struct {
	ServiceID     string                 `json:"serviceId"`
	ManifestPath  string                 `json:"manifestPath"`
	ManifestYAML  string                 `json:"manifestYaml"`
	DeclaredEnv   map[string]string      `json:"declaredEnv"`
	EnvFile       string                 `json:"envFile,omitempty"`
	InheritEnv    []string               `json:"inheritEnv"`
	EnvOverrides  DeploymentEnvOverrides `json:"envOverrides"`
	ReservedNames []string               `json:"reservedNames"`
}
