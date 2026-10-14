package contracts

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
