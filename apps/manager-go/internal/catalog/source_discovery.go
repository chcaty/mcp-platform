package catalog

import (
	"context"
	"errors"
	"fmt"
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/platform"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Local source discovery identifies the local mcp-services checkout. It mirrors
// the fixed repoId/commit/imageNamespace the Node.js implementation passes to
// scanCheckout.
const (
	localSourceRepoID         = "local"
	localSourceCommit         = "working-tree"
	localSourceImageNamespace = "local/mcp"
)

// defaultSourceWatchInterval is the polling cadence of the local source watcher.
const defaultSourceWatchInterval = time.Second

// sourceWatchDebounce is the quiet period between a detected change and the
// reconcile callback, mirroring the 400 ms debounce of the Node.js watcher.
const sourceWatchDebounce = 400 * time.Millisecond

// sourceWatchIgnoredDirectories are excluded from change detection.
var sourceWatchIgnoredDirectories = map[string]bool{
	".git": true, ".venv": true, ".pnpm-store": true, "node_modules": true,
	"__pycache__": true, ".pytest_cache": true, ".mypy_cache": true,
	".ruff_cache": true, ".next": true, "coverage": true, "data": true,
	"var": true, "outputs": true, "tests": true, "docs": true,
}

// sourceWatchIncludeExtensions are the file extensions that trigger a
// reconcile.
var sourceWatchIncludeExtensions = map[string]bool{
	".py": true, ".pyi": true, ".js": true, ".jsx": true, ".mjs": true,
	".cjs": true, ".ts": true, ".tsx": true, ".json": true, ".toml": true,
	".yaml": true, ".yml": true, ".html": true, ".css": true, ".sql": true,
	".graphql": true, ".gql": true,
}

// sourceWatchIncludeFiles are the exact file names that trigger a reconcile.
var sourceWatchIncludeFiles = map[string]bool{"mcp.yaml": true, ".env": true}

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
	// HealthPath and McpPath come from the manifest's `runtime` section and
	// default to /health and /mcp.
	HealthPath string `json:"healthPath"`
	McpPath    string `json:"mcpPath"`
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
			DisplayName:  platform.FirstNonEmpty(mcp.DisplayName, mcp.ID),
			HealthPath:   platform.FirstNonEmpty(mcp.Runtime.HealthPath, "/health"),
			McpPath:      platform.FirstNonEmpty(mcp.Runtime.McpPath, "/mcp"),
			Deployment: LocalSourceDeployment{
				Directory:     directory,
				Runtime:       platform.FirstNonEmpty(mcp.Development.Runtime, "auto"),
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

// SourceWatcher watches the local sources root and reports changes.
type SourceWatcher struct {
	cancel    context.CancelFunc
	closeOnce sync.Once
}

// SourceWatchOptions configures WatchSources.
type SourceWatchOptions struct {
	// Root is the local sources directory (e.g. <data>/mcp-services).
	Root string
	// Interval is the polling cadence; values <= 0 use one second.
	Interval time.Duration
	// RetryInterval is the delay after discovery or reconciliation fails;
	// values <= 0 use ten seconds.
	RetryInterval time.Duration
	// OnChange receives the discovered sources after a detected change. It is
	// called from the watcher goroutine and must not call Close.
	OnChange func(sources []DiscoveredSource)
	// OnChangeErr takes precedence over OnChange when set. A failure schedules
	// another attempt even when the source tree does not change again.
	OnChangeErr func(sources []DiscoveredSource) error
}

// WatchSources watches the local sources root and reports changes.
//
// Change detection is polling based, which also works on cross-OS filesystems
// such as WSL /mnt/c where native file watching is unreliable. The baseline
// signature is captured before WatchSources returns, so a change that happens
// afterwards is always reported.
func WatchSources(ctx context.Context, options SourceWatchOptions) (*SourceWatcher, error) {
	if err := os.MkdirAll(options.Root, 0o755); err != nil {
		return nil, err
	}
	baseline, err := sourceTreeSignature(options.Root)
	if err != nil {
		return nil, err
	}
	interval := options.Interval
	if interval <= 0 {
		interval = defaultSourceWatchInterval
	}
	retryInterval := options.RetryInterval
	if retryInterval <= 0 {
		retryInterval = 10 * time.Second
	}
	watchContext, cancel := context.WithCancel(ctx)
	watcher := &SourceWatcher{cancel: cancel}
	go watcher.run(watchContext, options, baseline, interval, retryInterval)
	return watcher, nil
}

// run polls the tree signature until the context is cancelled.
func (w *SourceWatcher) run(ctx context.Context, options SourceWatchOptions, baseline string, interval, retryInterval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	last := baseline
	var reconcileAt time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			signature, err := sourceTreeSignature(options.Root)
			if err != nil {
				slog.Warn("source discovery poll failed", "error", err)
				continue
			}
			now := time.Now()
			if signature != last {
				last = signature
				reconcileAt = now.Add(sourceWatchDebounce)
			}
			if reconcileAt.IsZero() || now.Before(reconcileAt) {
				continue
			}
			reconcileAt = time.Time{}
			sources, err := DiscoverSources(options.Root)
			if err != nil {
				slog.Warn("source discovery failed", "error", err)
				reconcileAt = now.Add(retryInterval)
				continue
			}
			if options.OnChangeErr != nil {
				if err := options.OnChangeErr(sources); err != nil {
					slog.Warn("source reconciliation failed; retrying", "error", err)
					reconcileAt = now.Add(retryInterval)
				}
				continue
			}
			if options.OnChange != nil {
				options.OnChange(sources)
			}
		}
	}
}

// Close stops the watcher. It is idempotent and does not block.
func (w *SourceWatcher) Close() error {
	w.closeOnce.Do(func() {
		if w.cancel != nil {
			w.cancel()
		}
	})
	return nil
}

// sourceTreeSignature fingerprints the tracked files below root.
func sourceTreeSignature(root string) (string, error) {
	entries := []string{}
	var visit func(directory string) error
	visit = func(directory string) error {
		children, err := os.ReadDir(directory)
		if err != nil {
			// A directory can disappear between traversal steps; the parent
			// event schedules another reconcile.
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		for _, child := range children {
			name := child.Name()
			if child.Type()&fs.ModeSymlink != 0 || sourceWatchIgnoredDirectories[name] {
				continue
			}
			path := filepath.Join(directory, name)
			info, err := child.Info()
			if err != nil {
				continue
			}
			if child.IsDir() {
				entries = append(entries, fmt.Sprintf("%s\x00d\x00%d", path, info.ModTime().UnixNano()))
				if err := visit(path); err != nil {
					return err
				}
				continue
			}
			if tracksSourceFile(name) {
				entries = append(entries, fmt.Sprintf("%s\x00f\x00%d\x00%d", path, info.Size(), info.ModTime().UnixNano()))
			}
		}
		return nil
	}
	if err := visit(root); err != nil {
		return "", err
	}
	sort.Strings(entries)
	return strings.Join(entries, "\n"), nil
}

// tracksSourceFile reports whether a file name can change a local MCP.
func tracksSourceFile(name string) bool {
	if sourceWatchIncludeFiles[name] {
		return true
	}
	return sourceWatchIncludeExtensions[strings.ToLower(filepath.Ext(name))]
}
