package contracts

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
	AutoRestart  *bool             `json:"autoRestart,omitempty"`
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
	Metadata    *MCPMetadata        `json:"metadata,omitempty"`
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
	Metadata          *MCPMetadata        `json:"metadata,omitempty"`
	Development       *McpDevelopmentSpec `json:"development,omitempty"`
	ManifestPath      string              `json:"manifestPath"`
	DockerfilePresent bool                `json:"dockerfilePresent"`
	Build             McpBuildSpec        `json:"build"`
	Runtime           McpRuntimeSpec      `json:"runtime"`
	ImageRepository   string              `json:"imageRepository"`
	ImageTags         []string            `json:"imageTags,omitempty"`
	Endpoints         []McpEndpoint       `json:"endpoints,omitempty"`
}
