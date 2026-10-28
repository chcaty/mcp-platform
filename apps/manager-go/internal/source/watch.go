package source

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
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
	".cache": true, ".venv-app": true,
}

// sourceWatchIncludeExtensions are the file extensions that trigger a
// reconcile.
var sourceWatchIncludeExtensions = map[string]bool{
	".py": true, ".pyi": true, ".js": true, ".jsx": true, ".mjs": true,
	".cjs": true, ".ts": true, ".tsx": true, ".json": true, ".toml": true,
	".yaml": true, ".yml": true, ".html": true, ".css": true, ".sql": true,
	".graphql": true, ".gql": true,
	".go": true,
}

// sourceWatchIncludeFiles are the exact file names that trigger a reconcile.
var sourceWatchIncludeFiles = map[string]bool{
	"mcp.yaml": true, ".env": true, "Dockerfile": true, ".dockerignore": true,
	"go.mod": true, "go.sum": true, "go.work": true, "go.work.sum": true,
	"requirements.txt": true, "constraints.txt": true,
	"uv.lock": true, "poetry.lock": true, "yarn.lock": true,
}

// Watcher watches the local sources root and reports changes.
type Watcher struct {
	cancel    context.CancelFunc
	closeOnce sync.Once
}

// WatchOptions configures Watch.
type WatchOptions struct {
	// Root is the local sources directory (e.g. <data>/mcp-services).
	Root string
	// Interval is the polling cadence; values <= 0 use one second.
	Interval time.Duration
	// RetryInterval is the delay after discovery or reconciliation fails;
	// values <= 0 use ten seconds.
	RetryInterval time.Duration
	// OnChange receives the discovered sources after a detected change. It is
	// called from the watcher goroutine and must not call Close.
	OnChange func(sources []LocalService)
	// OnChangeErr takes precedence over OnChange when set. A failure schedules
	// another attempt even when the source tree does not change again.
	OnChangeErr func(sources []LocalService) error
}

// Watch watches the local sources root and reports changes.
//
// Change detection is polling based, which also works on cross-OS filesystems
// such as WSL /mnt/c where native file watching is unreliable. The baseline
// signature is captured before Watch returns, so a change that happens
// afterwards is always reported.
func Watch(ctx context.Context, options WatchOptions) (*Watcher, error) {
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
	watcher := &Watcher{cancel: cancel}
	go watcher.run(watchContext, options, baseline, interval, retryInterval)
	return watcher, nil
}

// run polls the tree signature until the context is cancelled.
func (w *Watcher) run(ctx context.Context, options WatchOptions, baseline string, interval, retryInterval time.Duration) {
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
			sources, err := DiscoverLocal(options.Root)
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
func (w *Watcher) Close() error {
	w.closeOnce.Do(func() {
		if w.cancel != nil {
			w.cancel()
		}
	})
	return nil
}

// sourceTreeSignature fingerprints the tracked files below root.
func sourceTreeSignature(root string) (string, error) {
	digest := sha256.New()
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
			if child.IsDir() {
				// Track directory presence, not its mtime: creating an ignored
				// log/cache file must not trigger reconciliation of the parent.
				fmt.Fprintf(digest, "%s\x00d\x00", path)
				if err := visit(path); err != nil {
					return err
				}
				continue
			}
			if !tracksSourceFile(name) {
				continue
			}
			info, err := child.Info()
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			fmt.Fprintf(digest, "%s\x00f\x00%d\x00%d\x00", path, info.Size(), info.ModTime().UnixNano())
		}
		return nil
	}
	if err := visit(root); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// tracksSourceFile reports whether a file name can change a local MCP.
func tracksSourceFile(name string) bool {
	if sourceWatchIncludeFiles[name] || strings.HasPrefix(name, ".env.") {
		return true
	}
	return sourceWatchIncludeExtensions[strings.ToLower(filepath.Ext(name))]
}
