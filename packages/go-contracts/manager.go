package contracts

// This file holds the Manager-side domain types. They mirror the removed
// packages/contracts/src/types.ts field-for-field (identical JSON names), which
// is what keeps the Console and the stored documents wire-compatible with what
// the TypeScript Manager wrote.

// --- Downstream authentication ---

// DownstreamAuthentication describes how the Gateway authenticates to one
// downstream MCP server. Mirrors the TS union:
//
//	{ type: "bearer"; secretRef } | { type: "api-key"; secretRef; header }
type DownstreamAuthentication struct {
	Type      string `json:"type"`
	SecretRef string `json:"secretRef"`
	Header    string `json:"header,omitempty"`
}

// --- MCP server configuration ---

// McpServerConfig is the persisted configuration of one MCP server. It is the
// flattened union of the TS StdioServerConfig and HttpServerConfig.
type McpServerConfig struct {
	DisplayName string `json:"displayName"`
	Transport   string `json:"transport"` // "http" | "stdio"

	// HTTP transport.
	URL            string                    `json:"url,omitempty"`
	Headers        map[string]string         `json:"headers,omitempty"`
	Authentication *DownstreamAuthentication `json:"authentication,omitempty"`

	// stdio transport.
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Cwd     string            `json:"cwd,omitempty"`
	Env     map[string]string `json:"env,omitempty"`

	Enabled bool `json:"enabled"`
	Expose  bool `json:"expose"`
}

// --- Playground ---

// PlaygroundFileInput describes one binary argument of a playground tool.
type PlaygroundFileInput struct {
	Encoding         string   `json:"encoding"` // "base64" | "data-uri"
	Accept           []string `json:"accept,omitempty"`
	MaxSize          int      `json:"maxSize,omitempty"`
	FilenameArgument string   `json:"filenameArgument,omitempty"`
}

// ServerPlaygroundConfig is the per-server Console playground declaration.
type ServerPlaygroundConfig struct {
	Tools map[string]struct {
		FileInputs map[string]PlaygroundFileInput `json:"fileInputs,omitempty"`
	} `json:"tools"`
}

// --- Platform configuration ---

// PlatformConfig is the full platform configuration stored in the database.
type PlatformConfig struct {
	MCPServers     map[string]McpServerConfig           `json:"mcpServers"`
	DownstreamAuth map[string]*DownstreamAuthentication `json:"downstreamAuth,omitempty"`
	Playground     map[string]ServerPlaygroundConfig    `json:"playground,omitempty"`
	AccessGrants   []AccessGrant                        `json:"accessGrants"`
	ClaimMapping   ClaimMapping                         `json:"claimMapping"`
}

// --- Deploy-time environment overrides ---

// DeploymentEnvOverride is one of:
//
//	{ kind: "literal"; value } | { kind: "secret"; secretRef } | { kind: "remove" }
type DeploymentEnvOverride struct {
	Kind      string `json:"kind"`
	Value     string `json:"value,omitempty"`
	SecretRef string `json:"secretRef,omitempty"`
}

// DeploymentEnvOverrides maps an environment variable name to its override.
type DeploymentEnvOverrides map[string]DeploymentEnvOverride

// --- Runtime resources and autoscaling ---

// McpDockerResources mirrors the TS McpDockerResources.
type McpDockerResources struct {
	CPUs   float64 `json:"cpus,omitempty"`
	Memory string  `json:"memory,omitempty"`
}

// McpAutoscalingSpec mirrors the TS McpAutoscalingSpec.
type McpAutoscalingSpec struct {
	Enabled                     bool    `json:"enabled"`
	MinReplicas                 int     `json:"minReplicas,omitempty"`
	MaxReplicas                 int     `json:"maxReplicas,omitempty"`
	TargetActiveTasksPerReplica float64 `json:"targetActiveTasksPerReplica,omitempty"`
	CPUUtilization              float64 `json:"cpuUtilization,omitempty"`
}

// AutoscalingDefaults is the platform's default autoscaling policy.
type AutoscalingDefaults struct {
	MinReplicas                 int
	MaxReplicas                 int
	TargetActiveTasksPerReplica float64
}

// MCPAutoscalingDefaults mirrors MCP_AUTOSCALING_DEFAULTS.
//
// It is a function rather than an exported variable: a mutable package-level
// struct would let any one caller change the defaults every other caller reads.
func MCPAutoscalingDefaults() AutoscalingDefaults {
	return AutoscalingDefaults{MinReplicas: 1, MaxReplicas: 10, TargetActiveTasksPerReplica: 5}
}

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
	Image          string                 `json:"image"`
	Digest         string                 `json:"digest,omitempty"`
	ManifestCommit string                 `json:"manifestCommit,omitempty"`
	Runtime        *McpRuntimeSpec        `json:"runtime,omitempty"`
	EnvOverrides   DeploymentEnvOverrides `json:"envOverrides,omitempty"`
	Endpoints      []McpEndpoint          `json:"endpoints,omitempty"`
}

// Deployment mirrors the TS Deployment record.
type Deployment struct {
	ID               string                 `json:"id"`
	RepoID           string                 `json:"repoId"`
	McpID            string                 `json:"mcpId"`
	Image            string                 `json:"image"`
	Digest           string                 `json:"digest,omitempty"`
	ManifestCommit   string                 `json:"manifestCommit,omitempty"`
	PreviousRevision *DeploymentRevision    `json:"previousRevision,omitempty"`
	Driver           string                 `json:"driver"` // "docker" | "kubernetes"
	Namespace        string                 `json:"namespace,omitempty"`
	State            DeploymentState        `json:"state"`
	InternalURL      string                 `json:"internalUrl,omitempty"`
	ContainerID      string                 `json:"containerId,omitempty"`
	DeployedAt       string                 `json:"deployedAt,omitempty"`
	UpdatedAt        string                 `json:"updatedAt,omitempty"`
	Error            string                 `json:"error,omitempty"`
	PreviousImage    string                 `json:"previousImage,omitempty"`
	Runtime          *McpRuntimeSpec        `json:"runtime,omitempty"`
	EnvOverrides     DeploymentEnvOverrides `json:"envOverrides,omitempty"`
	Endpoints        []McpEndpoint          `json:"endpoints,omitempty"`
	Pods             []DeploymentPod        `json:"pods,omitempty"`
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

// --- Pipelines ---

// PipelinePhase is the lifecycle phase of a build→deploy pipeline.
type PipelinePhase string

const (
	PipelineQueued    PipelinePhase = "queued"
	PipelineBuilding  PipelinePhase = "building"
	PipelineDeploying PipelinePhase = "deploying"
	PipelineDone      PipelinePhase = "done"
	PipelineFailed    PipelinePhase = "failed"
)

// Pipeline mirrors the TS Pipeline record.
type Pipeline struct {
	ID           string                 `json:"id"`
	RepoID       string                 `json:"repoId"`
	McpID        string                 `json:"mcpId"`
	DeployID     string                 `json:"deployId,omitempty"`
	BuildID      string                 `json:"buildId,omitempty"`
	DeploymentID string                 `json:"deploymentId,omitempty"`
	Tag          string                 `json:"tag,omitempty"`
	Resources    *McpDockerResources    `json:"resources,omitempty"`
	EnvOverrides DeploymentEnvOverrides `json:"envOverrides,omitempty"`
	// VolumeSizes pins the PVC size of named mcp.yaml volumes during the
	// deployment stage of the pipeline.
	VolumeSizes DeploymentVolumeSizes `json:"volumeSizes,omitempty"`
	Phase       PipelinePhase         `json:"phase"`
	CreatedAt   string                `json:"createdAt"`
	FinishedAt  string                `json:"finishedAt,omitempty"`
	Error       string                `json:"error,omitempty"`
}

// --- Build ---

// BuildPhase is the lifecycle phase of an image build job.
type BuildPhase string

const (
	BuildQueued   BuildPhase = "queued"
	BuildCloning  BuildPhase = "cloning"
	BuildBuilding BuildPhase = "building"
	BuildPushing  BuildPhase = "pushing"
	BuildDone     BuildPhase = "done"
	BuildFailed   BuildPhase = "failed"
	BuildCanceled BuildPhase = "canceled"
)

// BuildJob mirrors the TS BuildJob record.
type BuildJob struct {
	ID              string      `json:"id"`
	RepoID          string      `json:"repoId"`
	McpID           string      `json:"mcpId"`
	Ref             string      `json:"ref"`
	Commit          string      `json:"commit,omitempty"`
	SourceRevision  string      `json:"sourceRevision,omitempty"`
	ImageRepository string      `json:"imageRepository"`
	Tag             string      `json:"tag"`
	Digest          string      `json:"digest,omitempty"`
	Manifest        *CatalogMcp `json:"manifest,omitempty"`
	Phase           BuildPhase  `json:"phase"`
	CreatedAt       string      `json:"createdAt"`
	StartedAt       string      `json:"startedAt,omitempty"`
	FinishedAt      string      `json:"finishedAt,omitempty"`
	Error           string      `json:"error,omitempty"`
}

// --- Tool publications ---

// ToolPublicationDraftBinding is one selected tool before publication.
type ToolPublicationDraftBinding struct {
	ExposedName    string `json:"exposedName"`
	SourceServerID string `json:"sourceServerId"`
	SourceToolName string `json:"sourceToolName"`
	Title          string `json:"title,omitempty"`
	Description    string `json:"description,omitempty"`
}

// ToolPublicationBinding (the immutable binding inside an active revision) is
// declared in types.go, because the Gateway data plane consumes it too.

// ToolPublicationRevision is one immutable published revision.
type ToolPublicationRevision struct {
	Revision    int                      `json:"revision"`
	PublishedAt string                   `json:"publishedAt"`
	Tools       []ToolPublicationBinding `json:"tools"`
}

// ToolPublication is the Manager-owned authoring state of one publication.
type ToolPublication struct {
	ID               string                        `json:"id"`
	DisplayName      string                        `json:"displayName"`
	Description      string                        `json:"description,omitempty"`
	Enabled          bool                          `json:"enabled"`
	Draft            []ToolPublicationDraftBinding `json:"draft"`
	ActiveRevision   *ToolPublicationRevision      `json:"activeRevision,omitempty"`
	PreviousRevision *ToolPublicationRevision      `json:"previousRevision,omitempty"`
	CreatedAt        string                        `json:"createdAt"`
	UpdatedAt        string                        `json:"updatedAt"`
}

// --- Service catalog ---

// McpServiceDesiredState mirrors the TS McpServiceDesiredState.
type McpServiceDesiredState string

const (
	DesiredCataloged McpServiceDesiredState = "cataloged"
	DesiredEnabled   McpServiceDesiredState = "enabled"
	DesiredDisabled  McpServiceDesiredState = "disabled"
)

// McpServiceObservedState mirrors the TS McpServiceObservedState.
type McpServiceObservedState string

const (
	ObservedDiscovered McpServiceObservedState = "discovered"
	ObservedStarting   McpServiceObservedState = "starting"
	ObservedConnected  McpServiceObservedState = "connected"
	ObservedDegraded   McpServiceObservedState = "degraded"
	ObservedError      McpServiceObservedState = "error"
	ObservedDisabled   McpServiceObservedState = "disabled"
	ObservedStopped    McpServiceObservedState = "stopped"
)

// McpServiceOrigin is the discriminated union of the TS McpServiceOrigin.
// Only the fields relevant to Type are populated.
type McpServiceOrigin struct {
	Type         string `json:"type"`
	RepoID       string `json:"repoId,omitempty"`
	McpID        string `json:"mcpId,omitempty"`
	Subdir       string `json:"subdir,omitempty"`
	Commit       string `json:"commit,omitempty"`
	DeploymentID string `json:"deploymentId,omitempty"`
	Image        string `json:"image,omitempty"`
	Directory    string `json:"directory,omitempty"`
	ManifestPath string `json:"manifestPath,omitempty"`
	Transport    string `json:"transport,omitempty"`
	Target       string `json:"target,omitempty"`
	RegistryURL  string `json:"registryUrl,omitempty"`
	ServerName   string `json:"serverName,omitempty"`
	Version      string `json:"version,omitempty"`
}

// McpCacheHint mirrors the TS McpCacheHint.
type McpCacheHint struct {
	TTLMs      int64  `json:"ttlMs,omitempty"`
	CacheScope string `json:"cacheScope,omitempty"`
}

// McpProtocolDiagnostics mirrors the TS McpProtocolDiagnostics.
type McpProtocolDiagnostics struct {
	NegotiatedVersion string                  `json:"negotiatedVersion,omitempty"`
	Era               string                  `json:"era,omitempty"`
	SupportedVersions []string                `json:"supportedVersions"`
	ServerInfo        map[string]any          `json:"serverInfo,omitempty"`
	Instructions      string                  `json:"instructions,omitempty"`
	Capabilities      map[string]any          `json:"capabilities"`
	Discover          *McpCacheHint           `json:"discover,omitempty"`
	Cache             map[string]McpCacheHint `json:"cache"`
	ConnectedAt       string                  `json:"connectedAt"`
}

// McpCapabilitySnapshot mirrors the TS McpCapabilitySnapshot.
type McpCapabilitySnapshot struct {
	CapturedAt string                  `json:"capturedAt"`
	Tools      []any                   `json:"tools"`
	Resources  []any                   `json:"resources"`
	Prompts    []any                   `json:"prompts"`
	Protocol   *McpProtocolDiagnostics `json:"protocol,omitempty"`
}

// McpServiceCatalogEntry is the durable control-plane view of one gateway route.
type McpServiceCatalogEntry struct {
	UID             string                  `json:"uid"`
	ID              string                  `json:"id"`
	DisplayName     string                  `json:"displayName"`
	Origins         []McpServiceOrigin      `json:"origins"`
	DesiredState    McpServiceDesiredState  `json:"desiredState"`
	ObservedState   McpServiceObservedState `json:"observedState"`
	Conflicts       []string                `json:"conflicts"`
	Error           string                  `json:"error,omitempty"`
	FirstSeenAt     string                  `json:"firstSeenAt"`
	LastSeenAt      string                  `json:"lastSeenAt"`
	LastConnectedAt string                  `json:"lastConnectedAt,omitempty"`
	UpdatedAt       string                  `json:"updatedAt"`
	Capabilities    *McpCapabilitySnapshot  `json:"capabilities,omitempty"`
}

// --- Service checks and conformance ---

// McpCheckStatus mirrors the TS McpCheckStatus.
type McpCheckStatus string

const (
	CheckPass    McpCheckStatus = "pass"
	CheckWarning McpCheckStatus = "warning"
	CheckFail    McpCheckStatus = "fail"
	CheckInfo    McpCheckStatus = "info"
)

// McpServiceCheck is one line of a service check report.
type McpServiceCheck struct {
	ID      string         `json:"id"`
	Label   string         `json:"label"`
	Status  McpCheckStatus `json:"status"`
	Message string         `json:"message"`
}

// McpServiceCheckReport mirrors the TS McpServiceCheckReport.
type McpServiceCheckReport struct {
	SchemaVersion int               `json:"schemaVersion"`
	ServerID      string            `json:"serverId"`
	Status        string            `json:"status"` // pass | warning | fail
	CheckedAt     string            `json:"checkedAt"`
	Checks        []McpServiceCheck `json:"checks"`
}

// McpConformanceReport mirrors the TS McpConformanceReport.
type McpConformanceReport struct {
	ServerID   string `json:"serverId"`
	Status     string `json:"status"` // passed | failed | unavailable
	StartedAt  string `json:"startedAt"`
	FinishedAt string `json:"finishedAt"`
	ExitCode   *int   `json:"exitCode,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Checks     []any  `json:"checks"`
	Output     string `json:"output,omitempty"`
}

// --- Repository ---

// RepositoryAuth is the Git authentication profile of a repository.
type RepositoryAuth string

const (
	RepositoryAuthHTTPSToken RepositoryAuth = "https-token"
	RepositoryAuthSSHKey     RepositoryAuth = "ssh-key"
)

// RepositorySpec is a registered Git repository.
type RepositorySpec struct {
	ID           string         `json:"id"`
	DisplayName  string         `json:"displayName,omitempty"`
	URL          string         `json:"url"`
	Auth         RepositoryAuth `json:"auth"`
	Username     string         `json:"username,omitempty"`
	SecretRef    string         `json:"secretRef,omitempty"`
	Ref          string         `json:"ref"`
	Enabled      bool           `json:"enabled"`
	MCPSelection *MCPSelection  `json:"mcpSelection,omitempty"`
}

// MCPSelection limits a monorepo checkout and scan to explicitly assigned MCP
// directories. MCP ids are also used as cone-mode sparse-checkout paths.
type MCPSelection struct {
	MCPIDs []string `json:"mcpIds"`
}

// RepositoryCheckout describes the local checkout of a repository.
type RepositoryCheckout struct {
	Directory string                `json:"directory,omitempty"`
	RepoID    string                `json:"repoId,omitempty"`
	Ref       string                `json:"ref,omitempty"`
	Commit    string                `json:"commit,omitempty"`
	SyncedAt  string                `json:"syncedAt,omitempty"`
	Error     string                `json:"error,omitempty"`
	Mcps      []CatalogMcp          `json:"mcps,omitempty"`
	Issues    []RepositoryScanIssue `json:"issues,omitempty"`
}

// RepositoryScanIssue is one problem the repository scan reported back to the
// Manager, with the path inside the repository it refers to.
type RepositoryScanIssue struct {
	Subdir  string `json:"subdir"`
	Message string `json:"message"`
}

// CatalogEntryView is the API view of one registered repository.
type CatalogEntryView struct {
	Spec     RepositorySpec      `json:"spec"`
	Checkout *RepositoryCheckout `json:"checkout,omitempty"`
}

// --- Image / build / runtime manifest specs ---

// McpImageSpec mirrors the TS McpImageSpec.
type McpImageSpec struct {
	Name string   `json:"name,omitempty"`
	Tags []string `json:"tags,omitempty"`
}

// McpBuildSpec mirrors the TS McpBuildSpec.
type McpBuildSpec struct {
	Context    string            `json:"context,omitempty"`
	Dockerfile string            `json:"dockerfile,omitempty"`
	BuildArgs  map[string]string `json:"buildArgs,omitempty"`
}

// McpDevelopmentSpec mirrors the TS McpDevelopmentSpec.
type McpDevelopmentSpec struct {
	Runtime      string            `json:"runtime,omitempty"`
	StartCommand []string          `json:"startCommand"`
	Port         int               `json:"port,omitempty"`
	Env          map[string]string `json:"env,omitempty"`
	EnvFile      string            `json:"envFile,omitempty"`
	InheritEnv   []string          `json:"inheritEnv,omitempty"`
}

// McpDockerRuntime mirrors the TS McpDockerRuntime.
type McpDockerRuntime struct {
	// Volumes maps a volume name to its mount path, optionally with a storage
	// size. Both declaration forms are accepted; see McpVolumeSpec.
	Volumes   map[string]McpVolumeSpec `json:"volumes,omitempty"`
	Labels    map[string]string        `json:"labels,omitempty"`
	Resources *McpDockerResources      `json:"resources,omitempty"`
}

// McpEndpointSpec mirrors the TS McpEndpointSpec.
type McpEndpointSpec struct {
	Path        string `json:"path"`
	ID          string `json:"id,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
}

// McpRuntimeSpec mirrors the TS McpRuntimeSpec.
type McpRuntimeSpec struct {
	Port        int                 `json:"port"`
	HealthPath  string              `json:"healthPath,omitempty"`
	McpPath     string              `json:"mcpPath,omitempty"`
	Endpoints   []McpEndpointSpec   `json:"endpoints,omitempty"`
	Env         map[string]string   `json:"env,omitempty"`
	Docker      *McpDockerRuntime   `json:"docker,omitempty"`
	Replicas    int                 `json:"replicas,omitempty"`
	Autoscaling *McpAutoscalingSpec `json:"autoscaling,omitempty"`
}

// McpEndpoint is a resolved gateway endpoint derived from a manifest.
type McpEndpoint struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Path        string `json:"path"`
}

// McpYaml mirrors the optional per-MCP manifest.
type McpYaml struct {
	ID          string              `json:"id,omitempty"`
	DisplayName string              `json:"displayName,omitempty"`
	Development *McpDevelopmentSpec `json:"development,omitempty"`
	Image       *McpImageSpec       `json:"image,omitempty"`
	Build       *McpBuildSpec       `json:"build,omitempty"`
	Runtime     *McpRuntimeSpec     `json:"runtime,omitempty"`
}

// CatalogMcp is a scanned MCP entry inside a synced repository checkout.
type CatalogMcp struct {
	RepoID            string              `json:"repoId"`
	Commit            string              `json:"commit"`
	SourceRevision    string              `json:"sourceRevision,omitempty"`
	Subdir            string              `json:"subdir"`
	ID                string              `json:"id"`
	DisplayName       string              `json:"displayName"`
	Development       *McpDevelopmentSpec `json:"development,omitempty"`
	ManifestPath      string              `json:"manifestPath"`
	DockerfilePresent bool                `json:"dockerfilePresent"`
	Build             McpBuildSpec        `json:"build"`
	Runtime           McpRuntimeSpec      `json:"runtime"`
	ImageRepository   string              `json:"imageRepository"`
	ImageTags         []string            `json:"imageTags,omitempty"`
	Endpoints         []McpEndpoint       `json:"endpoints,omitempty"`
}

// CanonicalJSON produces deterministic JSON for publication drift checks.
// This must match the TypeScript canonicalJson in tool-publications.ts.
func CanonicalJSON(v any) string {
	return string(stableJSON(v))
}
