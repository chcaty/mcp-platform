package contracts

const (
	MarketReleasePublished    = "published"
	MarketReleaseWithdrawn    = "withdrawn"
	MarketQualityPassed       = "passed"
	MarketQualityWarning      = "warning"
	MarketQualityFailed       = "failed"
	MarketQualityUnavailable  = "unavailable"
	MarketReleaseCheckPass    = "pass"
	MarketReleaseCheckWarning = "warning"
	MarketReleaseCheckFail    = "fail"
	MarketReleaseCheckInfo    = "info"
)

// MarketReleaseCheck is a safe, fixed-label summary, never a raw protocol error.
type MarketReleaseCheck struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Status   string `json:"status"`
	ServerID string `json:"serverId,omitempty"`
}

// MarketReleaseQuality records the checks actually run for this artifact.
// Native read-only checks do not claim complete protocol conformance.
type MarketReleaseQuality struct {
	Status    string               `json:"status"`
	CheckedAt string               `json:"checkedAt"`
	Kind      string               `json:"kind,omitempty"`
	Coverage  string               `json:"coverage,omitempty"`
	Checks    []MarketReleaseCheck `json:"checks"`
}

// MarketRelease is an immutable artifact identity plus its withdrawal state.
// Deployment specifications and secret-bearing manifest fields stay private.
type MarketRelease struct {
	ID              string               `json:"id"`
	EntryID         string               `json:"entryId"`
	RepoID          string               `json:"repoId"`
	McpID           string               `json:"mcpId"`
	Version         string               `json:"version"`
	Notes           string               `json:"notes,omitempty"`
	Status          string               `json:"status"`
	Revision        int                  `json:"revision"`
	PublishedAt     string               `json:"publishedAt"`
	WithdrawnAt     string               `json:"withdrawnAt,omitempty"`
	WithdrawReason  string               `json:"withdrawReason,omitempty"`
	Commit          string               `json:"commit"`
	SourceRevision  string               `json:"sourceRevision,omitempty"`
	ImageRepository string               `json:"imageRepository"`
	Tag             string               `json:"tag"`
	Digest          string               `json:"digest"`
	BuildID         string               `json:"buildId"`
	DeploymentID    string               `json:"deploymentId"`
	Metadata        *MCPMetadata         `json:"metadata,omitempty"`
	Quality         MarketReleaseQuality `json:"quality"`
}

// MarketReleaseCandidate is a server-resolved artifact and quality gate preview.
type MarketReleaseCandidate struct {
	DeploymentID    string               `json:"deploymentId"`
	Commit          string               `json:"commit"`
	Digest          string               `json:"digest"`
	BuildID         string               `json:"buildId"`
	ImageRepository string               `json:"imageRepository"`
	SourceRevision  string               `json:"sourceRevision,omitempty"`
	Fingerprint     string               `json:"fingerprint"`
	Quality         MarketReleaseQuality `json:"quality"`
}

type MarketReleaseList struct {
	Items  []MarketRelease `json:"items"`
	Total  int             `json:"total"`
	Offset int             `json:"offset"`
	Limit  int             `json:"limit"`
}
