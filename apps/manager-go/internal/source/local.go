package source

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/configvalue"
)

// Local source discovery uses a stable catalog identity for the working tree.
const (
	localSourceRepoID         = "local"
	localSourceCommit         = "working-tree"
	localSourceImageNamespace = "local/mcp"
)

// LocalService is one MCP directory found under the local sources root.
//
// It carries everything the supervisor and the Console's runtime-config editor
// need: where the manifest is, how the service is started, and the HTTP config
// the Manager registers once the process is healthy.
type LocalService struct {
	ID           string                 `json:"id"`
	Directory    string                 `json:"directory"`
	ManifestPath string                 `json:"manifestPath"`
	DisplayName  string                 `json:"displayName"`
	Metadata     *contracts.MCPMetadata `json:"metadata,omitempty"`
	// SourceRevision fingerprints restart-sensitive files without exposing them
	// through the local runtime API.
	SourceRevision string `json:"-"`
	// Deployment is the local-process spec derived from mcp.yaml.
	Deployment LocalCommand `json:"deployment"`
	// HealthPath and MCPPath come from the manifest's `runtime` section and
	// default to /health and /mcp.
	HealthPath string `json:"healthPath"`
	MCPPath    string `json:"mcpPath"`
	// EnvOverrides are the Console-managed per-service environment overrides,
	// filled in when the source is reconciled. They are kept with the source so
	// the runtime-config view can show what is actually applied.
	EnvOverrides contracts.DeploymentEnvOverrides `json:"envOverrides,omitempty"`
}

// LocalCommand is the `development` section of a local mcp.yaml,
// resolved against the source directory.
//
// EnvFile is resolved relative to the service directory so the supervisor
// reads the file selected by the manifest.
type LocalCommand struct {
	Directory     string            `json:"directory"`
	Runtime       string            `json:"runtime,omitempty"`
	StartCommand  []string          `json:"startCommand"`
	AutoRestart   bool              `json:"-"`
	RequestedPort int               `json:"requestedPort,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
	EnvFile       string            `json:"envFile,omitempty"`
	InheritEnv    []string          `json:"inheritEnv,omitempty"`
}

// DiscoverLocal scans the local mcp-services directory for manifests.
//
// It reuses the checkout scanner (same Dockerfile + mcp.yaml boundaries as Git)
// and keeps only the directories that declare a `development` section, because
// only those can be supervised as local processes.
func DiscoverLocal(root string) ([]LocalService, error) {
	return DiscoverLocalContext(context.Background(), root)
}

// DiscoverLocalContext cancels local content fingerprinting between files and
// streaming reads. The shared manifest scanner completes its current scan.
func DiscoverLocalContext(ctx context.Context, root string) ([]LocalService, error) {
	return DiscoverLocalWithOptions(ctx, root, LocalWatchOptions{})
}

// DiscoverLocalWithOptions applies the same source selection as Watch.
func DiscoverLocalWithOptions(ctx context.Context, root string, options LocalWatchOptions) ([]LocalService, error) {
	result, err := DiscoverLocalResultWithOptions(ctx, root, options)
	return result.Services, err
}

// DiscoverLocalResult discovers valid local services and reports per-directory
// failures independently. A global scan failure or cancellation returns an error.
func DiscoverLocalResult(ctx context.Context, root string) (LocalDiscovery, error) {
	return DiscoverLocalResultWithOptions(ctx, root, LocalWatchOptions{})
}

// DiscoverLocalResultWithOptions preserves per-directory failures with a custom
// source selection, including explicitly selected environment files.
func DiscoverLocalResultWithOptions(ctx context.Context, root string, options LocalWatchOptions) (LocalDiscovery, error) {
	if err := ctx.Err(); err != nil {
		return LocalDiscovery{}, err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return LocalDiscovery{}, err
	}
	result, err := scanCheckoutWithFailures(ScanOptions{
		RepoID:                localSourceRepoID,
		Commit:                localSourceCommit,
		Root:                  root,
		DefaultImageNamespace: localSourceImageNamespace,
	}, false)
	if err != nil {
		return LocalDiscovery{}, err
	}
	for _, issue := range result.Issues {
		location := issue.Path
		if location == "" {
			location = "."
		}
		slog.Warn("source discovery issue", "path", location, "message", issue.Message)
	}

	sources := make([]LocalService, 0, len(result.Mcps))
	failures := make([]LocalFailure, 0, len(result.failures))
	for subdir, failure := range result.failures {
		directory, err := filepath.Abs(filepath.Join(root, filepath.FromSlash(subdir)))
		if err != nil {
			return LocalDiscovery{}, err
		}
		failures = append(failures, LocalFailure{Directory: directory, Err: failure.err, CoversDescendants: failure.coversDescendants})
	}
	for _, mcp := range result.Mcps {
		if err := ctx.Err(); err != nil {
			return LocalDiscovery{}, err
		}
		if _, failed := result.failures[mcp.Subdir]; failed {
			continue
		}
		if mcp.Development == nil {
			continue
		}
		directory, err := filepath.Abs(filepath.Join(root, filepath.FromSlash(mcp.Subdir)))
		if err != nil {
			return LocalDiscovery{}, err
		}
		manifestPath := mcp.ManifestPath
		if manifestPath == "" {
			manifestPath = "mcp.yaml"
		}
		// The manifest may name the env file relative to the service directory;
		// resolving it here means the supervisor never has to guess which
		// directory a relative path was relative to.
		envFile := ""
		if strings.TrimSpace(mcp.Development.EnvFile) != "" {
			envFile = mcp.Development.EnvFile
			if !filepath.IsAbs(envFile) {
				envFile = filepath.Join(directory, filepath.FromSlash(envFile))
			}
		}
		autoRestart := mcp.Development.AutoRestart == nil || *mcp.Development.AutoRestart
		revision := ""
		if autoRestart {
			revision, err = localSourceRevision(ctx, directory, envFile, options)
			if err != nil {
				if ctx.Err() != nil {
					return LocalDiscovery{}, ctx.Err()
				}
				failures = append(failures, LocalFailure{Directory: directory, Err: err, CoversDescendants: true})
				continue
			}
		}
		sources = append(sources, LocalService{
			ID:             mcp.ID,
			Directory:      directory,
			ManifestPath:   filepath.Join(root, filepath.FromSlash(manifestPath)),
			DisplayName:    configvalue.FirstNonEmpty(mcp.DisplayName, mcp.ID),
			Metadata:       contracts.CloneMCPMetadata(mcp.Metadata),
			SourceRevision: revision,
			HealthPath:     configvalue.FirstNonEmpty(mcp.Runtime.HealthPath, "/health"),
			MCPPath:        configvalue.FirstNonEmpty(mcp.Runtime.McpPath, "/mcp"),
			Deployment: LocalCommand{
				Directory:     directory,
				Runtime:       configvalue.FirstNonEmpty(mcp.Development.Runtime, "auto"),
				StartCommand:  mcp.Development.StartCommand,
				AutoRestart:   autoRestart,
				RequestedPort: mcp.Development.Port,
				// The manifest's runtime env is the base the development env
				// overrides.
				Env:        mergeStringMaps(mcp.Runtime.Env, mcp.Development.Env),
				EnvFile:    envFile,
				InheritEnv: mcp.Development.InheritEnv,
			},
		})
	}
	if err := ctx.Err(); err != nil {
		return LocalDiscovery{}, err
	}
	sort.Slice(sources, func(left, right int) bool { return sources[left].ID < sources[right].ID })
	sort.Slice(failures, func(left, right int) bool { return failures[left].Directory < failures[right].Directory })
	return LocalDiscovery{Services: sources, Failures: failures}, nil
}

// mergeStringMaps overlays the second map on the first without mutating either.
func mergeStringMaps(base, overlay map[string]string) map[string]string {
	if len(base) == 0 && len(overlay) == 0 {
		return nil
	}
	merged := make(map[string]string, len(base)+len(overlay))
	for key, value := range base {
		merged[key] = value
	}
	for key, value := range overlay {
		merged[key] = value
	}
	return merged
}
