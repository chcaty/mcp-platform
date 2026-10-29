package source

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"time"
)

// defaultSourceWatchInterval is the polling cadence of the local source watcher.
const defaultSourceWatchInterval = time.Second

// sourceWatchDebounce is the quiet period between a detected change and the
// reconcile callback, mirroring the 400 ms debounce of the Node.js watcher.
const sourceWatchDebounce = 400 * time.Millisecond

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
	// Selection is shared with local content fingerprinting.
	Selection LocalWatchOptions
	// RetryInterval is the delay after discovery or reconciliation fails;
	// values <= 0 use ten seconds.
	RetryInterval time.Duration
	// OnChange receives the discovered sources after a detected change. It is
	// called from the watcher goroutine and must not call Close.
	OnChange func(sources []LocalService)
	// OnChangeErr takes precedence over OnChange when set. A failure schedules
	// another attempt even when the source tree does not change again.
	OnChangeErr func(sources []LocalService) error
	// OnDirty takes precedence over both callbacks above and skips discovery.
	// Use it when the receiver discovers sources inside its own serialized
	// reconcile operation. The context is cancelled when the watcher closes.
	OnDirty func(context.Context) error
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
	manifests := make(sourceManifestCache)
	baseline, err := manifests.signatureWithOptions(options.Root, options.Selection)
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
	go watcher.run(watchContext, options, manifests, baseline, interval, retryInterval)
	return watcher, nil
}

// run polls the tree signature until the context is cancelled.
func (w *Watcher) run(ctx context.Context, options WatchOptions, manifests sourceManifestCache, baseline string, interval, retryInterval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	last := baseline
	var reconcileAt time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			signature, err := manifests.signatureWithOptions(options.Root, options.Selection)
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
			if options.OnDirty != nil {
				if err := options.OnDirty(ctx); err != nil && ctx.Err() == nil {
					slog.Warn("source reconciliation failed; retrying", "error", err)
					reconcileAt = time.Now().Add(retryInterval)
				}
				continue
			}
			sources, err := DiscoverLocalWithOptions(ctx, options.Root, options.Selection)
			if err != nil {
				slog.Warn("source discovery failed", "error", err)
				reconcileAt = time.Now().Add(retryInterval)
				continue
			}
			if options.OnChangeErr != nil {
				if err := options.OnChangeErr(sources); err != nil {
					slog.Warn("source reconciliation failed; retrying", "error", err)
					reconcileAt = time.Now().Add(retryInterval)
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
