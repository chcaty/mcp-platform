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
	// ResolveBuildSource returns the manifest and URL from one repository scan.
	ResolveBuildSource(ctx context.Context, repoID, mcpID, ref string) (*contracts.CatalogMcp, string, error)
	// CheckoutDirectory returns the local checkout directory of a repository,
	// or an empty string when it has none.
	CheckoutDirectory(repoID string) string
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

// ExecutionInput describes the source and output passed to the image builder.
type ExecutionInput struct {
	RepositoryID    string            `json:"repositoryId"`
	RepositoryURL   string            `json:"repositoryUrl"`
	Commit          string            `json:"commit"`
	Subdirectory    string            `json:"subdirectory"`
	Context         string            `json:"context"`
	Dockerfile      string            `json:"dockerfile"`
	ImageRepository string            `json:"imageRepository"`
	Tags            []string          `json:"tags"`
	BuildArgs       map[string]string `json:"buildArgs"`
}

// ExecutionResult mirrors the TS BuildExecutionResult.
type ExecutionResult struct {
	Digest string
}
