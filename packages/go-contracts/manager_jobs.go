package contracts

// --- Pipelines ---

// PipelinePhase is the lifecycle phase of a build→deploy pipeline.
type PipelinePhase string

const (
	PipelineQueued    PipelinePhase = "queued"
	PipelineBuilding  PipelinePhase = "building"
	PipelineDeploying PipelinePhase = "deploying"
	PipelineCanceling PipelinePhase = "canceling"
	PipelineFailing   PipelinePhase = "failing"
	PipelineCanceled  PipelinePhase = "canceled"
	PipelineDone      PipelinePhase = "done"
	PipelineFailed    PipelinePhase = "failed"
)

// Pipeline mirrors the TS Pipeline record.
type Pipeline struct {
	ID             string                 `json:"id"`
	RepoID         string                 `json:"repoId"`
	McpID          string                 `json:"mcpId"`
	Ref            string                 `json:"ref,omitempty"`
	PipIndexPreset string                 `json:"pipIndexPreset,omitempty"`
	DeployID       string                 `json:"deployId,omitempty"`
	BuildID        string                 `json:"buildId,omitempty"`
	DeploymentID   string                 `json:"deploymentId,omitempty"`
	Tag            string                 `json:"tag,omitempty"`
	Resources      *McpDockerResources    `json:"resources,omitempty"`
	EnvOverrides   DeploymentEnvOverrides `json:"envOverrides,omitempty"`
	// VolumeSizes pins the PVC size of named mcp.yaml volumes during the
	// deployment stage of the pipeline.
	VolumeSizes DeploymentVolumeSizes `json:"volumeSizes,omitempty"`
	Phase       PipelinePhase         `json:"phase"`
	// Stage identifies the operation that last began, including after failure.
	Stage      string `json:"stage,omitempty"`
	CreatedAt  string `json:"createdAt"`
	FinishedAt string `json:"finishedAt,omitempty"`
	Error      string `json:"error,omitempty"`
}

// --- Build ---

// BuildPhase is the lifecycle phase of an image build job.
type BuildPhase string

const (
	BuildQueued    BuildPhase = "queued"
	BuildCloning   BuildPhase = "cloning"
	BuildBuilding  BuildPhase = "building"
	BuildPushing   BuildPhase = "pushing"
	BuildCanceling BuildPhase = "canceling"
	BuildDone      BuildPhase = "done"
	BuildFailed    BuildPhase = "failed"
	BuildCanceled  BuildPhase = "canceled"
)

// BuildJob mirrors the TS BuildJob record.
type BuildCheck struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

type BuildJob struct {
	ID              string       `json:"id"`
	RepoID          string       `json:"repoId"`
	McpID           string       `json:"mcpId"`
	Ref             string       `json:"ref"`
	PipIndexPreset  string       `json:"pipIndexPreset,omitempty"`
	PipIndexSource  string       `json:"pipIndexSource,omitempty"`
	PipIndexURL     string       `json:"pipIndexUrl,omitempty"`
	Commit          string       `json:"commit,omitempty"`
	SourceRevision  string       `json:"sourceRevision,omitempty"`
	ImageRepository string       `json:"imageRepository"`
	Tag             string       `json:"tag"`
	Digest          string       `json:"digest,omitempty"`
	Manifest        *CatalogMcp  `json:"manifest,omitempty"`
	Checks          []BuildCheck `json:"checks,omitempty"`
	Phase           BuildPhase   `json:"phase"`
	CreatedAt       string       `json:"createdAt"`
	StartedAt       string       `json:"startedAt,omitempty"`
	FinishedAt      string       `json:"finishedAt,omitempty"`
	Error           string       `json:"error,omitempty"`
}
