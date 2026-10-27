package pipeline

import (
	"context"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/changes"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/platform"
	"github.com/mcp-platform/manager/internal/work"
)

// PipelineBuilds is the build-manager slice the pipeline needs.
//
// It is declared here rather than imported from internal/build so the pipeline
// manager depends on behaviour, not on the concrete build manager.
type PipelineBuilds interface {
	// TriggerWithID idempotently dispatches the child id persisted by the parent.
	TriggerWithID(ctx context.Context, id, repoID, mcpID, ref, preset string) (*contracts.BuildJob, error)
	// Job returns one build job, or nil when it is unknown.
	Job(ctx context.Context, id string) (*contracts.BuildJob, error)
	// Cancel persists cancellation before signaling the child executor.
	Cancel(ctx context.Context, id string) (*contracts.BuildJob, error)
}

// PipelineDeployments is the deployment-manager slice the pipeline needs.
type PipelineDeployments interface {
	// Deploy builds and starts (or resumes) one MCP instance.
	Deploy(ctx context.Context, options PipelineDeployOptions) (*contracts.Deployment, error)
	// Get returns one deployment, or nil when it is unknown.
	Get(ctx context.Context, id string) (*contracts.Deployment, error)
}

// PipelineDeployOptions mirrors the deploy request the pipeline issues.
type PipelineDeployOptions struct {
	RepoID       string
	McpID        string
	Tag          string
	Digest       string
	Manifest     *contracts.CatalogMcp
	DeployID     string
	Resources    *contracts.McpDockerResources
	EnvOverrides contracts.DeploymentEnvOverrides
	// VolumeSizes pins the PVC size of named mcp.yaml volumes for this deploy.
	VolumeSizes contracts.DeploymentVolumeSizes
	// Resume carries the `resume: Boolean(initial.tag)` hint: a tag means the
	// image was already built and pushed by an earlier attempt, so the driver
	// must skip the work it already completed (image pull, a running container
	// of the same image) instead of repeating it.
	Resume bool
}

// defaultPipelinePollInterval is how often a pipeline re-checks its build.
const defaultPipelinePollInterval = 800 * time.Millisecond

// defaultBuildTimeout bounds how long a pipeline waits for its build.
const defaultBuildTimeout = 20 * time.Minute

// Options configures the pipeline manager.
type Options struct {
	// Store persists the pipelines.
	Store database.StateStore[PipelinesDocument]
	// Builds triggers and observes build jobs.
	Builds PipelineBuilds
	// Deployments deploys the image the build produced.
	Deployments PipelineDeployments
	// PollInterval is the build poll interval (default 800ms).
	PollInterval time.Duration
	// Concurrency is how many pipelines may build+deploy at the same time
	// (default 1). Each pipeline is independent, so this only bounds how many
	// run concurrently.
	Concurrency int
	// DispatchRetryInterval retries persisted runnable records after temporary
	// state/child-store failures. Zero uses five seconds.
	DispatchRetryInterval time.Duration
	// OnSettled is invoked after a pipeline reaches a terminal phase so the
	// caller can publish route snapshots or refresh the live gateway registry.
	//
	// A returned error fails the pipeline after the build and deployment have
	// finished; retry reuses the artifact and republishes the route.
	OnSettled func(ctx context.Context, pipeline contracts.Pipeline, deployment *contracts.Deployment) error
}

// Manager builds and deploys MCP instances as one pipeline: it triggers
// the BuildKit build, waits for its terminal state, then deploys the produced
// image tag and records the deployment. It executes in the background and
// persists its state.
type Manager struct {
	store        database.StateStore[PipelinesDocument]
	changes      *changes.Index
	builds       PipelineBuilds
	deployments  PipelineDeployments
	pollInterval time.Duration
	buildTimeout time.Duration

	// queue owns the pending pipeline ids, the active-drain count and the
	// concurrency limit; it is shared with the build manager.
	queue      *platform.JobQueue
	dispatcher *work.Dispatcher
	pending    *work.Pending

	// mu guards onSettled, which the composition root installs after the
	// manager is built.
	mu        sync.Mutex
	onSettled func(ctx context.Context, pipeline contracts.Pipeline, deployment *contracts.Deployment) error
}

// TriggerOptions is the pipeline start request.
type TriggerOptions struct {
	// RepoID is the registered repository to build.
	RepoID string
	// McpID is the MCP inside that repository.
	McpID string
	// Ref pins a pipeline to the source commit the operator reviewed.
	Ref string
	// PipIndexPreset overrides the dependency source for this pipeline's build.
	PipIndexPreset string
	// DeployID is the optional instance id for the deployment (defaults to
	// McpID).
	DeployID string
	// Resources overrides the deployment resources at deploy time.
	Resources *contracts.McpDockerResources
	// EnvOverrides are environment edits applied during the deployment stage.
	EnvOverrides contracts.DeploymentEnvOverrides
	// VolumeSizes are PVC size overrides applied during the deployment stage,
	// keyed by the mcp.yaml volume name.
	VolumeSizes contracts.DeploymentVolumeSizes
}

// NewManager creates a pipeline manager.
func NewManager(options Options) *Manager {
	pollInterval := options.PollInterval
	if pollInterval <= 0 {
		pollInterval = defaultPipelinePollInterval
	}
	concurrency := options.Concurrency
	if concurrency < 1 {
		concurrency = 1
	}
	manager := &Manager{
		store:        options.Store,
		changes:      trackPipelineChanges(options.Store),
		builds:       options.Builds,
		deployments:  options.Deployments,
		pollInterval: pollInterval,
		buildTimeout: pipelineDurationFromEnv("MCP_BUILD_TIMEOUT_MS", defaultBuildTimeout),
		onSettled:    options.OnSettled,
	}
	manager.queue = platform.NewJobQueue(concurrency, manager.runQueuedPipeline)
	manager.pending = pendingPipelines(options.Store)
	manager.dispatcher = work.NewDispatcher(manager.queue, manager.pending, options.DispatchRetryInterval)
	return manager
}

// SetOnSettled installs the terminal-phase hook.
//
// It is a setter rather than a constructor option because the hook needs the
// HTTP layer (route publication, server registration and audit), which is built
// after the pipeline manager. Setting it later is the only ordering that lets
// the composition root wire all three.
func (m *Manager) SetOnSettled(fn func(ctx context.Context, pipeline contracts.Pipeline, deployment *contracts.Deployment) error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onSettled = fn
}

// pipelineNowISO renders the current time the way the TS `new Date().toISOString()`
// does: UTC with millisecond precision.
func pipelineNowISO() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
}

// pipelineDurationFromEnv reads a millisecond duration from the environment.
func pipelineDurationFromEnv(name string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed < 0 {
		return fallback
	}
	return time.Duration(parsed) * time.Millisecond
}
