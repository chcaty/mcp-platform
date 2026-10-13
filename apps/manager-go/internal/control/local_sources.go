package control

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/catalog"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/platform"
	"github.com/mcp-platform/manager/internal/runtime"
)

// LocalSourceProvider is the supervisor a source host drives.
//
// It is an interface so the host's own bookkeeping (which services are
// registered, when the registry is synchronized, what the Console can read) is
// testable without spawning processes.
type LocalSourceProvider interface {
	Reconcile(ctx context.Context, sources []runtime.LocalProcessSource) ([]runtime.LocalProcessSource, error)
	ReconcileError(serviceID string) error
}

// SourceRegistry registers and drops the servers a local source host publishes.
//
// It is the narrow port the host needs, so its bookkeeping is testable without a
// live Gateway connection: *Registry satisfies it in production.
type SourceRegistry interface {
	Reload(ctx context.Context, id string, config contracts.McpServerConfig) (*ServerSnapshot, error)
	Remove(ctx context.Context, id string) error
}

// LocalSourceHostOptions configures local source hosting.
type LocalSourceHostOptions struct {
	// Directory is the sources root (MCP_SOURCES_DIR).
	Directory string
	// Provider supervises the discovered services.
	Provider LocalSourceProvider
	// Registry is the Manager's own runtime registry: it is what makes a local
	// service appear in /api/servers and what the Console's status view reads.
	Registry SourceRegistry
	// Config is the platform configuration. A service the operator configured by
	// hand wins over the discovered one, and a discovered service is never
	// registered when the same id is configured explicitly.
	Config *database.ConfigStore
	// Overrides are the Console-managed environment overrides per service id.
	Overrides *runtime.LocalRuntimeConfigStore
	// Publish republishes the route snapshot.
	Publish func(ctx context.Context) error
	// RefreshCatalog refreshes the derived service catalog.
	RefreshCatalog func() error
	// OnSynced is called after the supervisor reconciles the desired configs,
	// so a caller can expose them (the Console's runtime-config view).
	OnSynced func(sources map[string]catalog.DiscoveredSource, configs map[string]contracts.McpServerConfig)
}

// LocalSourceHost discovers local source MCPs, supervises them and publishes
// them.
//
// It mirrors the local-hosting path of the removed apps/manager/src/main.ts: discovery,
// `reconcileLocalServices`, `synchronizeRegistry` and the source watcher. Without
// it nothing in the Manager ever started a local service, and `/api/capabilities`
// promised a supervisor that did not exist.
type LocalSourceHost struct {
	directory string
	provider  LocalSourceProvider
	registry  SourceRegistry
	config    *database.ConfigStore
	overrides *runtime.LocalRuntimeConfigStore
	publishMu sync.RWMutex
	publish   func(ctx context.Context) error
	refresh   func() error
	onSynced  func(map[string]catalog.DiscoveredSource, map[string]contracts.McpServerConfig)

	mu sync.RWMutex
	// sources is the last discovered set, and configs the last reconciled ones.
	// The Console's runtime-config view reads them, and the next reconcile diffs
	// against the previous ids to know which registrations to drop.
	sources map[string]catalog.DiscoveredSource
	configs map[string]contracts.McpServerConfig
	// registered tracks successful local registry writes, so failed removals
	// remain eligible for retry after the desired configs have changed.
	registered map[string]contracts.McpServerConfig

	// reconcileMu serializes reconciles: a watcher tick and an API call must not
	// interleave and leave the registry describing a set that no longer runs.
	reconcileMu sync.Mutex
	// localErrors records failures this host detected before the supervisor was
	// reached (an unresolvable environment secret, for instance).
	localErrors map[string]error
}

// NewLocalSourceHost creates a source host.
func NewLocalSourceHost(options LocalSourceHostOptions) *LocalSourceHost {
	return &LocalSourceHost{
		directory:   strings.TrimSpace(options.Directory),
		provider:    options.Provider,
		registry:    options.Registry,
		config:      options.Config,
		overrides:   options.Overrides,
		publish:     options.Publish,
		refresh:     options.RefreshCatalog,
		onSynced:    options.OnSynced,
		sources:     map[string]catalog.DiscoveredSource{},
		configs:     map[string]contracts.McpServerConfig{},
		registered:  map[string]contracts.McpServerConfig{},
		localErrors: map[string]error{},
	}
}

// SetPublisher installs the route publisher. It is a setter because the host is
// built before the control plane it publishes through.
func (h *LocalSourceHost) SetPublisher(publish func(ctx context.Context) error) {
	h.publishMu.Lock()
	defer h.publishMu.Unlock()
	h.publish = publish
}

// SetCatalogRefresh installs the derived-catalog refresh.
func (h *LocalSourceHost) SetCatalogRefresh(refresh func() error) {
	h.publishMu.Lock()
	defer h.publishMu.Unlock()
	h.refresh = refresh
}

// Directory returns the configured sources root.
func (h *LocalSourceHost) Directory() string { return h.directory }

// Stop shuts every supervised service down.
func (h *LocalSourceHost) Stop(ctx context.Context) {
	if stopper, ok := h.provider.(interface{ StopAll(context.Context) error }); ok {
		if err := stopper.StopAll(ctx); err != nil {
			slog.Warn("[source-discovery] stopping local services failed", "error", err)
		}
	}
}

// publisher and catalogRefresh read the installed hooks under the lock.
func (h *LocalSourceHost) publisher() func(context.Context) error {
	h.publishMu.RLock()
	defer h.publishMu.RUnlock()
	return h.publish
}

func (h *LocalSourceHost) catalogRefresh() func() error {
	h.publishMu.RLock()
	defer h.publishMu.RUnlock()
	return h.refresh
}

// Sources returns the last discovered set, keyed by service id.
func (h *LocalSourceHost) Sources() map[string]catalog.DiscoveredSource {
	h.mu.RLock()
	defer h.mu.RUnlock()
	copied := make(map[string]catalog.DiscoveredSource, len(h.sources))
	for id, source := range h.sources {
		copied[id] = source
	}
	return copied
}

// Configs returns the last reconciled per-source server configs.
func (h *LocalSourceHost) Configs() map[string]contracts.McpServerConfig {
	h.mu.RLock()
	defer h.mu.RUnlock()
	copied := make(map[string]contracts.McpServerConfig, len(h.configs))
	for id, config := range h.configs {
		copied[id] = config
	}
	return copied
}

// ServiceError returns the last reconcile error of one service, or nil.
//
// Both sources are consulted: the supervisor's own start failure, and a failure
// this host detected first (an unresolvable environment secret).
func (h *LocalSourceHost) ServiceError(serviceID string) error {
	h.mu.RLock()
	local := h.localErrors[serviceID]
	h.mu.RUnlock()
	if local != nil {
		return local
	}
	if h.provider == nil {
		return nil
	}
	return h.provider.ReconcileError(serviceID)
}

// Reconcile discovers the sources, brings the supervised set in line with them
// and synchronizes the registry and the route snapshot.
//
// A discovery or reconcile failure is returned but never fatal: the caller
// (startup recovery or the watcher) retries, and the previously registered
// services keep serving in the meantime.
func (h *LocalSourceHost) Reconcile(ctx context.Context) (map[string]contracts.McpServerConfig, error) {
	if h.provider == nil {
		return nil, fmt.Errorf("local source hosting has no supervisor configured")
	}
	h.reconcileMu.Lock()
	defer h.reconcileMu.Unlock()

	discovered, err := catalog.DiscoverSources(h.directory)
	if err != nil {
		return nil, fmt.Errorf("discovering local sources: %w", err)
	}

	// The Console's per-service environment overrides are part of the desired
	// spec, so a change to them takes effect on the next reconcile.
	desired := make([]runtime.LocalProcessSource, 0, len(discovered))
	sources := make(map[string]catalog.DiscoveredSource, len(discovered))
	nextErrors := map[string]error{}
	for _, source := range discovered {
		spec := runtime.LocalProcessSpec{
			ServiceID:  source.ID,
			Command:    source.Deployment.StartCommand,
			Directory:  source.Deployment.Directory,
			Env:        source.Deployment.Env,
			EnvFile:    source.Deployment.EnvFile,
			InheritEnv: source.Deployment.InheritEnv,
			Port:       source.Deployment.RequestedPort,
			HealthPath: source.HealthPath,
			McpPath:    source.McpPath,
		}
		if h.overrides != nil {
			if overrides := h.overrides.Get(source.ID); overrides != nil && len(*overrides) > 0 {
				source.EnvOverrides = *overrides
				// Secret references are resolved here, at the last moment before
				// the child is spawned, exactly like the Node supervisor. A
				// failure leaves the manifest environment in place (so a running
				// service keeps running) and is reported against the service.
				resolved, err := runtime.ApplyEnvironmentOverrides(spec.Env, *overrides)
				if err != nil {
					nextErrors[source.ID] = err
					slog.Error("[source-discovery] environment overrides could not be applied",
						"service", source.ID, "error", err)
				} else {
					spec.Env = resolved
				}
			}
		}
		sources[source.ID] = source
		desired = append(desired, runtime.LocalProcessSource{ServiceID: source.ID, Spec: spec, Enabled: true})
	}
	// Preparing a source can install dependencies for minutes. Publish discovery
	// before that work so the catalog can show the service as starting.
	h.mu.Lock()
	h.sources = sources
	h.localErrors = nextErrors
	h.mu.Unlock()

	// A healthy source becomes routable and visible immediately. Reconcile still
	// receives the complete desired set, so the supervisor can stop removed MCPs
	// without treating an unstarted sibling as removed.
	var active []runtime.LocalProcessSource
	if progressive, ok := h.provider.(interface {
		ReconcileWithProgress(context.Context, []runtime.LocalProcessSource, func(runtime.LocalProcessSource)) ([]runtime.LocalProcessSource, error)
	}); ok {
		active, err = progressive.ReconcileWithProgress(ctx, desired, func(source runtime.LocalProcessSource) {
			config := localSourceServerConfig(source, sources[source.ServiceID])
			h.mu.Lock()
			ready := make(map[string]contracts.McpServerConfig, len(h.configs)+1)
			for id, current := range h.configs {
				if _, exists := sources[id]; exists {
					ready[id] = current
				}
			}
			ready[source.ServiceID] = config
			h.configs = ready
			h.mu.Unlock()
			if publishErr := h.synchronizeRegistry(ctx, ready); publishErr != nil {
				slog.Warn("[source-discovery] publishing ready source failed; final synchronization will retry",
					"service", source.ServiceID, "error", publishErr)
			}
			if refresh := h.catalogRefresh(); refresh != nil {
				if refreshErr := refresh(); refreshErr != nil {
					slog.Warn("[source-discovery] refreshing ready source failed; final synchronization will retry",
						"service", source.ServiceID, "error", refreshErr)
				}
			}
			if h.onSynced != nil {
				h.onSynced(sources, ready)
			}
		})
	} else {
		active, err = h.provider.Reconcile(ctx, desired)
	}
	if err != nil {
		return nil, fmt.Errorf("reconciling local sources: %w", err)
	}

	configs := make(map[string]contracts.McpServerConfig, len(active))
	for _, source := range active {
		configs[source.ServiceID] = localSourceServerConfig(source, sources[source.ServiceID])
	}

	h.mu.Lock()
	h.configs = configs
	h.mu.Unlock()

	syncErr := h.synchronizeRegistry(ctx, configs)
	if refresh := h.catalogRefresh(); refresh != nil {
		if err := refresh(); err != nil {
			syncErr = errors.Join(syncErr, fmt.Errorf("refreshing service catalog: %w", err))
		}
	}
	if h.onSynced != nil {
		h.onSynced(sources, configs)
	}
	return configs, syncErr
}

func localSourceServerConfig(source runtime.LocalProcessSource, discovered catalog.DiscoveredSource) contracts.McpServerConfig {
	return contracts.McpServerConfig{
		DisplayName: platform.FirstNonEmpty(discovered.DisplayName, source.ServiceID),
		Transport:   "http",
		URL:         source.URL,
		Enabled:     true,
		Expose:      true,
	}
}

// synchronizeRegistry publishes the new snapshot, drops the registrations of
// services that disappeared and registers the ones that appeared.
//
// A service the operator configured by hand always wins: the platform config is
// authoritative for an id it names, so a discovered service with the same id is
// neither registered nor published from here.
func (h *LocalSourceHost) synchronizeRegistry(ctx context.Context, next map[string]contracts.McpServerConfig) error {
	configured := func(id string) bool {
		if h.config == nil {
			return false
		}
		config := h.config.Get()
		if config == nil {
			return false
		}
		_, ok := config.MCPServers[id]
		return ok
	}

	var syncErrors []error
	if publish := h.publisher(); publish != nil {
		if err := publish(ctx); err != nil {
			syncErrors = append(syncErrors, fmt.Errorf("publishing local routes: %w", err))
		}
	}
	if h.registry == nil {
		return errors.Join(syncErrors...)
	}

	ids := make([]string, 0, len(h.registered))
	for id := range h.registered {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if _, kept := next[id]; kept || configured(id) {
			continue
		}
		if err := h.registry.Remove(ctx, id); err != nil {
			syncErrors = append(syncErrors, fmt.Errorf("removing local service %s: %w", id, err))
		} else {
			delete(h.registered, id)
		}
	}

	ids = ids[:0]
	for id := range next {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if configured(id) {
			// The platform config owns this id; registering the discovered
			// endpoint too would race the operator's own definition.
			continue
		}
		if _, err := h.registry.Reload(ctx, id, next[id]); err != nil {
			syncErrors = append(syncErrors, fmt.Errorf("registering local service %s: %w", id, err))
		} else {
			h.registered[id] = next[id]
		}
	}
	return errors.Join(syncErrors...)
}

// StartReconcileLoop reconciles on startup and source changes, retrying failures.
//
// It returns immediately: the Node Manager deliberately does not block its HTTP
// listener on a source-tree scan, because on a large tree the Console would see
// connection refusals for a long time.
func (h *LocalSourceHost) StartReconcileLoop(ctx context.Context) *catalog.SourceWatcher {
	go func() {
		for {
			if _, err := h.Reconcile(ctx); err == nil {
				return
			} else {
				slog.Error("[source-discovery] reconciliation failed; retrying", "error", err)
			}
			timer := time.NewTimer(10 * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}()

	watcher, err := catalog.WatchSources(ctx, catalog.SourceWatchOptions{
		Root: h.directory,
		OnChangeErr: func([]catalog.DiscoveredSource) error {
			_, err := h.Reconcile(ctx)
			return err
		},
	})
	if err != nil {
		slog.Error("[source-discovery] source watcher failed to start; changes need a restart", "error", err)
		return nil
	}
	return watcher
}
