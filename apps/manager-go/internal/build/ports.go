package build

import (
	"context"

	"github.com/mcp-platform/contracts"
)

// CatalogLookup is the slice of the repository catalog the build manager needs.
//
// It is declared here rather than imported from internal/source/catalog so the build
// manager stays testable and does not depend on the concrete catalog service.
type CatalogLookup interface {
	// Sync clones or fetches the given repositories (all of them when the slice
	// is empty) so the scanned entries describe the current source.
	Sync(ctx context.Context, ids []string) error
	// ResolveMCPAtRef scans an explicit ref without changing the registered
	// repository's configured ref or published catalog snapshot.
	ResolveMCPAtRef(ctx context.Context, repoID, mcpID, ref string) (*contracts.CatalogMcp, error)
	// FindMCP returns the scanned MCP entry of a repository, or nil when the
	// MCP does not exist in it. It answers from the last scan, so a caller that
	// needs current source must Sync first.
	FindMCP(ctx context.Context, repoID, mcpID string) (*contracts.CatalogMcp, error)
	// CheckoutDirectory returns the local checkout directory of a repository,
	// or an empty string when it has none.
	CheckoutDirectory(repoID string) string
	// Get returns the catalog view of one registered repository, or nil when it
	// is unknown.
	Get(ctx context.Context, repoID string) (*contracts.CatalogEntryView, error)
}

// Executor is the language-neutral image build port. The concrete
// BuildKit executor in internal/runtime satisfies it structurally.
type Executor interface {
	// Probe reports whether the configured builder is usable.
	Probe(ctx context.Context) (BuildkitStatus, error)
	// Build executes one build, streaming output through onLog.
	Build(ctx context.Context, input ExecutionInput, onLog func(string)) (ExecutionResult, error)
}

// BuildkitStatus is the `buildkit` object of /api/settings/infra-status.
//
// It is the wire contract in the removed apps/manager/src/build/manager.ts and the Console
// reads `status === "ok"` to decide between a green and a red indicator
// (features/settings/runtime-status-strip.tsx). An `available` boolean instead leaves
// the strip showing a permanent "不可用" no matter how healthy the builder is.
type BuildkitStatus struct {
	// Builder is the builder instance used for image builds (IMAGE_BUILDER or
	// "mcp-builder").
	Builder string `json:"builder"`
	// Status is "ok" or "error".
	Status string `json:"status"`
	// Detail is the human-readable builder line (endpoint and buildkit version).
	Detail string `json:"detail,omitempty"`
	// Error is the failure reason when Status is "error".
	Error string `json:"error,omitempty"`
}

// Buildkit status values.
const (
	BuildkitOK    = "ok"
	BuildkitError = "error"
)

// ExecutionInput mirrors the TS BuildExecutionInput: everything one image build
// needs, independent of the tool that executes it.
type ExecutionInput struct {
	RepositoryID     string
	RepositoryURL    string
	Commit           string
	Authentication   string // "https-token" | "ssh-key"
	Username         string
	SecretRef        string
	Subdirectory     string
	Context          string
	Dockerfile       string
	Builder          string
	ImageRepository  string
	Tags             []string
	BuildArgs        map[string]string
	PushRetries      int
	PushRetryDelayMs int
}

// ExecutionResult mirrors the TS BuildExecutionResult.
type ExecutionResult struct {
	Digest string
}
