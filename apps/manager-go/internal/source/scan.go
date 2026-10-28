// Package source scans MCP sources, fingerprints build inputs and discovers local services.
package source

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/mcp-platform/contracts"
	mcpmanifest "github.com/mcp-platform/manager/internal/source/manifest"
)

// ScanIssue is one manifest problem found while scanning.
//
// Path is the repository-relative directory the issue belongs to ("" is the
// checkout root). The
// message carries the manifest file name and, for parser findings, the
// manifest-internal path (for example `mcp.yaml: $.runtime.endpoints: ...`).
type ScanIssue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// ScanResult is the outcome of scanning one checkout.
type ScanResult struct {
	Mcps   []contracts.CatalogMcp `json:"mcps"`
	Issues []ScanIssue            `json:"issues"`
}

// ScanOptions configures a scan.
type ScanOptions struct {
	// RepoID is the catalog repository id; it names a root-level MCP that has
	// no directory of its own.
	RepoID string
	// Commit is the commit the checkout is pinned to (may be empty for a local
	// working tree).
	Commit string
	// Root is the checkout directory to walk.
	Root string
	// DefaultImageNamespace is the registry namespace prefixed to derived image
	// names (`<namespace>/<mcp id>`) when the manifest declares no image name.
	DefaultImageNamespace string
}

// IDPattern is the canonical MCP/server id pattern shared with the
// rest of the platform (route ids, docker service names).
const IDPattern = mcpmanifest.IDPattern

// Directory scanning uses the same build defaults as manifest validation.
const (
	defaultBuildContext = mcpmanifest.DefaultBuildContext
	defaultDockerfile   = mcpmanifest.DefaultDockerfile
)

// manifestFileNames are the accepted manifest names, in priority order. YAML is
// a superset of JSON, so both are decoded with the same parser.
var manifestFileNames = []string{"mcp.yaml", "mcp.json"}

var (
	mcpIDPattern    = regexp.MustCompile(IDPattern)
	pathSlugPattern = regexp.MustCompile(`[^A-Za-z0-9_-]+`)
)

// Scan walks a checkout for mcp.yaml / mcp.json manifests and resolves the
// effective build/runtime/endpoint specs, applying the documented defaults.
//
// A directory containing a manifest is an MCP root and the walk stops below it.
// A directory containing only a Dockerfile is an MCP root unless one of its
// descendants declares a manifest. Problems (an unparsable manifest, a missing
// Dockerfile, an invalid or duplicate id, a Dockerfile shadowed by manifests
// below) are reported as issues instead of entries.
func Scan(options ScanOptions) (ScanResult, error) {
	return scanCheckout(options, true)
}

// scanCheckout is the shared implementation. computeSourceRevision is false for
// local source discovery, which fingerprints its own tree.
func scanCheckout(options ScanOptions, computeSourceRevision bool) (ScanResult, error) {
	result, err := scanCheckoutWithFailures(options, computeSourceRevision)
	return result.ScanResult, err
}

type checkoutResult struct {
	ScanResult
	failures map[string]scanFailure
}

func scanCheckoutWithFailures(options ScanOptions, computeSourceRevision bool) (checkoutResult, error) {
	root, err := filepath.Abs(options.Root)
	if err != nil {
		return checkoutResult{}, fmt.Errorf("resolve checkout root: %w", err)
	}
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		return checkoutResult{}, fmt.Errorf("resolve checkout root: %w", err)
	}
	if info, err := os.Stat(rootReal); err != nil || !info.IsDir() {
		return checkoutResult{}, fmt.Errorf("checkout root %s is not a directory", root)
	}
	options.Root = root
	scanner := &checkoutScanner{
		options:               options,
		rootReal:              rootReal,
		computeSourceRevision: computeSourceRevision,
		seenIDs:               make(map[string]bool),
		idDirectories:         make(map[string]string),
		failures:              make(map[string]scanFailure),
		issues:                []ScanIssue{},
	}
	visited, err := scanner.visit("")
	if err != nil {
		return checkoutResult{}, err
	}
	return checkoutResult{ScanResult: ScanResult{Mcps: visited.entries, Issues: scanner.issues}, failures: scanner.failures}, nil
}
