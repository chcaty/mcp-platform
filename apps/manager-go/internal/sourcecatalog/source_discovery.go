package sourcecatalog

import (
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/configvalue"
)

// Local source discovery identifies the local mcp-services checkout. It mirrors
// the fixed repoId/commit/imageNamespace the Node.js implementation passes to
// scanCheckout.
const (
	localSourceRepoID         = "local"
	localSourceCommit         = "working-tree"
	localSourceImageNamespace = "local/mcp"
)

// DiscoveredSource is one MCP directory found under the local sources root.
//
// It carries everything the supervisor and the Console's runtime-config editor
// need: where the manifest is, how the service is started, and the HTTP config
// the Manager registers once the process is healthy.
type DiscoveredSource struct {
	ID           string `json:"id"`
	Directory    string `json:"directory"`
	ManifestPath string `json:"manifestPath"`
	DisplayName  string `json:"displayName"`
	// Deployment is the local-process spec derived from mcp.yaml.
	Deployment LocalSourceDeployment `json:"deployment"`
	// HealthPath and MCPPath come from the manifest's `runtime` section and
	// default to /health and /mcp.
	HealthPath string `json:"healthPath"`
	MCPPath    string `json:"mcpPath"`
	// EnvOverrides are the Console-managed per-service environment overrides,
	// filled in when the source is reconciled. They are kept with the source so
	// the runtime-config view can show what is actually applied.
	EnvOverrides contracts.DeploymentEnvOverrides `json:"envOverrides,omitempty"`
}

// LocalSourceDeployment is the `development` section of a local mcp.yaml,
// resolved against the source directory.
//
// It mirrors LocalProcessDeployment in the removed apps/manager/src/source-discovery.ts,
// including the resolved envFile path: the manifest may name it relative to the
// service directory, and the supervisor has to read the file it actually meant.
type LocalSourceDeployment struct {
	Directory     string            `json:"directory"`
	Runtime       string            `json:"runtime,omitempty"`
	StartCommand  []string          `json:"startCommand"`
	RequestedPort int               `json:"requestedPort,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
	EnvFile       string            `json:"envFile,omitempty"`
	InheritEnv    []string          `json:"inheritEnv,omitempty"`
}

// DiscoverSources scans the local mcp-services directory for manifests.
//
// It reuses the checkout scanner (same Dockerfile + mcp.yaml boundaries as Git)
// and keeps only the directories that declare a `development` section, because
// only those can be supervised as local processes.
func DiscoverSources(root string) ([]DiscoveredSource, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	result, err := scanCheckout(ScanOptions{
		RepoID:                localSourceRepoID,
		Commit:                localSourceCommit,
		Root:                  root,
		DefaultImageNamespace: localSourceImageNamespace,
	}, false)
	if err != nil {
		return nil, err
	}
	for _, issue := range result.Issues {
		location := issue.Path
		if location == "" {
			location = "."
		}
		slog.Warn("source discovery issue", "path", location, "message", issue.Message)
	}

	sources := make([]DiscoveredSource, 0, len(result.Mcps))
	for _, mcp := range result.Mcps {
		if mcp.Development == nil {
			continue
		}
		directory, err := filepath.Abs(filepath.Join(root, filepath.FromSlash(mcp.Subdir)))
		if err != nil {
			return nil, err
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
		sources = append(sources, DiscoveredSource{
			ID:           mcp.ID,
			Directory:    directory,
			ManifestPath: filepath.Join(root, filepath.FromSlash(manifestPath)),
			DisplayName:  configvalue.FirstNonEmpty(mcp.DisplayName, mcp.ID),
			HealthPath:   configvalue.FirstNonEmpty(mcp.Runtime.HealthPath, "/health"),
			MCPPath:      configvalue.FirstNonEmpty(mcp.Runtime.McpPath, "/mcp"),
			Deployment: LocalSourceDeployment{
				Directory:     directory,
				Runtime:       configvalue.FirstNonEmpty(mcp.Development.Runtime, "auto"),
				StartCommand:  mcp.Development.StartCommand,
				RequestedPort: mcp.Development.Port,
				// The manifest's runtime env is the base the development env
				// overrides, exactly like the Node discovery.
				Env:        mergeStringMaps(mcp.Runtime.Env, mcp.Development.Env),
				EnvFile:    envFile,
				InheritEnv: mcp.Development.InheritEnv,
			},
		})
	}
	sort.Slice(sources, func(left, right int) bool { return sources[left].ID < sources[right].ID })
	return sources, nil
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
