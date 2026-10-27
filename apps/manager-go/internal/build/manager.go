// Package build implements the control-plane image build queue.
//
// It resolves catalog metadata for one MCP, hands the actual image build to a
// language-neutral Executor port (the BuildKit executor lives in
// internal/runtime), tracks every job phase in a persisted document and
// streams each job's output into a per-job log file.
//
// Mirrors the removed apps/manager/src/build/manager.ts.
package build

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mcp-platform/manager/internal/changes"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/platform"
	"github.com/mcp-platform/manager/internal/work"
)

// ManagerOptions configures the build manager.
type ManagerOptions struct {
	// Store persists the build jobs.
	Store database.StateStore[BuildsDocument]
	// Catalog resolves repository and MCP metadata.
	Catalog CatalogLookup
	// LogDirectory holds one `<jobID>.log` file per job.
	LogDirectory string
	// Builder is the BuildKit builder instance (default IMAGE_BUILDER or
	// "mcp-builder").
	Builder string
	// Executor performs the actual image build.
	Executor Executor
	// Concurrency is the number of parallel builds; default 1 (serial keeps the
	// BuildKit cache warm). Values below 1 are clamped to 1.
	Concurrency int
	// DispatchRetryInterval bounds retry of persisted runnable records after a
	// transient claim/cleanup failure. Zero uses five seconds.
	DispatchRetryInterval time.Duration
	// PushRetries is how many times a build whose image was built but whose
	// registry push failed is re-attempted in place. Zero means unset: it falls
	// back to MCP_BUILD_PUSH_RETRIES (default 2). A negative value disables
	// retries. The value is forwarded to the Executor, which owns the retry
	// loop, exactly as in the TS BuildExecutionInput.
	PushRetries int
	// PushRetryDelayMs is the backoff between push retries in milliseconds.
	// Zero means unset: it falls back to MCP_BUILD_PUSH_RETRY_DELAY_MS
	// (default 3000). A negative value means no delay.
	PushRetryDelayMs int
}

// Manager runs image builds and tracks their jobs.
type Manager struct {
	store            database.StateStore[BuildsDocument]
	changes          *changes.Index
	catalog          CatalogLookup
	logDirectory     string
	builder          string
	executor         Executor
	pushRetries      int
	pushRetryDelayMs int

	// queue owns the pending job ids, the active-drain count and the
	// concurrency limit; it is shared with the pipeline manager.
	queue      *platform.JobQueue
	dispatcher *work.Dispatcher
	pending    *work.Pending

	// mu guards logWarnings, which records at most one log-write warning per job.
	mu          sync.Mutex
	logWarnings map[string]bool
}

// NewManager creates a build manager.
func NewManager(options ManagerOptions) *Manager {
	builder := strings.TrimSpace(options.Builder)
	if builder == "" {
		builder = strings.TrimSpace(os.Getenv("IMAGE_BUILDER"))
	}
	if builder == "" {
		builder = "mcp-builder"
	}

	concurrency := options.Concurrency
	if concurrency < 1 {
		concurrency = 1
	}

	pushRetries := options.PushRetries
	if pushRetries == 0 {
		pushRetries = intFromEnv("MCP_BUILD_PUSH_RETRIES", 2)
	}
	if pushRetries < 0 {
		pushRetries = 0
	}

	pushRetryDelayMs := options.PushRetryDelayMs
	if pushRetryDelayMs == 0 {
		pushRetryDelayMs = intFromEnv("MCP_BUILD_PUSH_RETRY_DELAY_MS", 3_000)
	}
	if pushRetryDelayMs < 0 {
		pushRetryDelayMs = 0
	}

	manager := &Manager{
		store:            options.Store,
		changes:          trackBuildChanges(options.Store),
		catalog:          options.Catalog,
		logDirectory:     options.LogDirectory,
		builder:          builder,
		executor:         options.Executor,
		pushRetries:      pushRetries,
		pushRetryDelayMs: pushRetryDelayMs,
		logWarnings:      map[string]bool{},
	}
	manager.queue = platform.NewJobQueue(concurrency, manager.runQueuedJob)
	manager.pending = pendingBuilds(options.Store)
	manager.dispatcher = work.NewDispatcher(manager.queue, manager.pending, options.DispatchRetryInterval)
	return manager
}

// BuilderName returns the BuildKit builder requested from the executor.
func (m *Manager) BuilderName() string { return m.builder }

// nowISO renders the current time the way the TS `new Date().toISOString()`
// does: UTC with millisecond precision.
func nowISO() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
}

// fallback returns value, or the fallback when value is blank.
func fallback(value, alternative string) string {
	if strings.TrimSpace(value) == "" {
		return alternative
	}
	return value
}

// intFromEnv reads an integer environment variable, falling back to a default.
func intFromEnv(name string, fallbackValue int) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallbackValue
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil {
		return fallbackValue
	}
	return parsed
}
