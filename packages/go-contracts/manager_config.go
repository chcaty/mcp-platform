package contracts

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
	DisplayName string       `json:"displayName"`
	Transport   string       `json:"transport"` // "http" | "stdio"
	Metadata    *MCPMetadata `json:"metadata,omitempty"`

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
