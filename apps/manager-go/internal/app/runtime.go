package app

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mcp-platform/manager/internal/bootstrap"
	"github.com/mcp-platform/manager/internal/control"
	localhosting "github.com/mcp-platform/manager/internal/hosting/local"
	mcpregistry "github.com/mcp-platform/manager/internal/mcp/registry"
	"github.com/mcp-platform/manager/internal/runtime"
	dockerruntime "github.com/mcp-platform/manager/internal/runtime/docker"
	kuberuntime "github.com/mcp-platform/manager/internal/runtime/kubernetes"
)

// newRuntimeDriver builds the runtime provider the configuration selected:
// Kubernetes when RUNTIME_PROVIDER is kubernetes, Docker otherwise.
func newRuntimeDriver(config *bootstrap.Config) (runtime.Driver, error) {
	if config.RuntimeProvider == "kubernetes" {
		return kuberuntime.New(kuberuntime.Options{
			Namespace:       config.KubeNamespace,
			ImagePullSecret: config.KubeImagePullSecret,
			StorageClass:    config.KubeStorageClass,
		})
	}
	return dockerruntime.New(dockerruntime.Options{
		Network: config.McpInternalNetwork,
	})
}

// startLocalSources begins supervising the local source MCPs and returns a stop
// function that shuts every child down.
//
// The first reconcile runs in the background, deliberately: the Node Manager does
// not block its HTTP listener on a source-tree scan, because on a large tree the
// Console would see connection refusals for as long as the scan takes.
func startLocalSources(ctx context.Context, plane *control.Plane, host *localhosting.Host, logger *slog.Logger) func() {
	if plane == nil || host == nil {
		return func() {}
	}
	host.SetPublisher(func(publishCtx context.Context) error { return plane.PublishRoutes(publishCtx) })
	host.SetCatalogRefresh(func() error { return plane.Reconcile(ctx) })
	watcher := host.StartReconcileLoop(ctx)
	logger.Info("local source hosting started", "sources", planSourceDirectory(host))

	return func() {
		if watcher != nil {
			_ = watcher.Close()
		}
		// Children must not outlive the Manager: they keep their ports bound, so
		// the next Manager could not start the same services.
		stopCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		host.Stop(stopCtx)
	}
}

// planSourceDirectory describes the configured sources root for the startup log.
func planSourceDirectory(host *localhosting.Host) string {
	if host == nil {
		return ""
	}
	return host.Directory()
}

// startTopologyRefresh polls the runtime for replica changes and republishes the
// route snapshot when the set moved.
//
// Only the Kubernetes provider needs it: the docker provider's replicas are all
// local and any deploy republishes anyway. Mirrors scheduleTopologyRefresh in
// the removed apps/manager/src/main.ts, including its "never keep the process alive to poll"
// behaviour and its tolerance of a runtime hiccup.
func startTopologyRefresh(ctx context.Context, plane *control.Plane, config *bootstrap.Config, logger *slog.Logger) func() {
	if config.RuntimeProvider != "kubernetes" || config.PodRefreshInterval <= 0 {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	ticker := time.NewTicker(config.PodRefreshInterval)
	done := make(chan struct{})
	var refreshing atomic.Bool

	go func() {
		defer close(done)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			if !refreshing.CompareAndSwap(false, true) {
				continue
			}
			func() {
				defer refreshing.Store(false)
				changed, err := plane.RefreshPodsAndRepublish(ctx)
				if err != nil {
					logger.Error("[topology] replica refresh failed", "error", err)
					return
				}
				if changed {
					logger.Info("[topology] replica set changed; republished the route snapshot")
				}
			}()
		}
	}()

	return func() {
		cancel()
		<-done
	}
}

// startCatalogSync rebuilds the derived service catalog whenever the Gateway
// registry changes, and returns a stop function.
//
// The catalog is a projection of the registry — reconcileCatalog reads
// Registry.List() to learn what each Gateway currently observes — so a Gateway
// that connects, reloads or leaves makes the published catalog stale until
// something rebuilds it. The Node Manager wired exactly this:
// `registry.onChange(() => refreshServiceCatalog())`.
//
// It must not run on the registry's stack: notify() fires from inside
// Registry.Reload, while Reconcile does database work and republishes routes —
// inline it would slow every reload and let a publish re-enter the reload path.
// Requests are therefore recorded and drained by at most one goroutine, which
// coalesces a burst of changes into one rebuild (the refreshing/queued pair the
// Node implementation used).
//
// `reconcile` is passed in rather than taken from the plane so the coalescing
// can be tested without a database or a Gateway.
func startCatalogSync(ctx context.Context, reconcile func(context.Context) error,
	registry *mcpregistry.Registry, logger *slog.Logger) func() {
	ctx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	var (
		mu      sync.Mutex
		running bool
		pending bool
		stopped bool
	)

	// drain rebuilds until no further change was requested while it ran. `running`
	// is cleared under the same lock that request() checks, so a change arriving
	// as the drainer exits either extends this drain or starts a new one — never
	// neither.
	drain := func() {
		for {
			mu.Lock()
			if !pending {
				running = false
				mu.Unlock()
				return
			}
			pending = false
			mu.Unlock()

			if ctx.Err() != nil {
				mu.Lock()
				running, pending = false, false
				mu.Unlock()
				return
			}
			if err := reconcile(ctx); err != nil && ctx.Err() == nil {
				logger.Error("[service-catalog] synchronization failed", "error", err)
			}
		}
	}

	request := func() {
		mu.Lock()
		if stopped {
			mu.Unlock()
			return
		}
		pending = true
		start := !running
		running = true
		if start {
			workers.Add(1)
		}
		mu.Unlock()
		if start {
			go func() { defer workers.Done(); drain() }()
		}
	}

	unsubscribe := registry.Subscribe(request)
	return func() {
		mu.Lock()
		stopped = true
		pending = false
		mu.Unlock()
		unsubscribe()
		cancel()
		workers.Wait()
	}
}

// driverNamespace is the namespace recorded on a deployment. Mirrors the
// TypeScript `driver.kind === "kubernetes" ? runtimeNamespace : undefined`.
func driverNamespace(driver runtime.Driver, config *bootstrap.Config) string {
	if driver != nil && driver.Kind() == "kubernetes" {
		return config.KubeNamespace
	}
	return ""
}
