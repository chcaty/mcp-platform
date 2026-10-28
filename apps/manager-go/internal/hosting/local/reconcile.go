package local

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/configvalue"
	localprocess "github.com/mcp-platform/manager/internal/hosting/local/process"
	"github.com/mcp-platform/manager/internal/platform/envoverrides"
	mcpsource "github.com/mcp-platform/manager/internal/source"
)

// Reconcile discovers the sources, brings the supervised set in line with them
// and synchronizes the registry and the route snapshot.
//
// A discovery or reconcile failure is returned but never fatal: the caller
// (startup recovery or the watcher) retries, and the previously registered
// services keep serving in the meantime.
func (h *Host) Reconcile(ctx context.Context) (map[string]contracts.McpServerConfig, error) {
	if h.supervisor == nil {
		return nil, fmt.Errorf("local source hosting has no supervisor configured")
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(h.lifetime, cancel)
	defer stop()
	defer cancel()
	if err := h.lifetime.Err(); err != nil {
		return nil, err
	}
	if err := h.reconcileGate.Acquire(ctx, 1); err != nil {
		return nil, err
	}
	defer h.reconcileGate.Release(1)

	discovered, err := mcpsource.DiscoverLocalContext(ctx, h.directory)
	if err != nil {
		return nil, fmt.Errorf("discovering local sources: %w", err)
	}

	// The Console's per-service environment overrides are part of the desired
	// spec, so a change to them takes effect on the next reconcile.
	desired := make([]localprocess.Source, 0, len(discovered))
	sources := make(map[string]mcpsource.LocalService, len(discovered))
	nextErrors := map[string]error{}
	for _, source := range discovered {
		spec := localprocess.Spec{
			ServiceID:      source.ID,
			Command:        source.Deployment.StartCommand,
			Directory:      source.Deployment.Directory,
			Env:            source.Deployment.Env,
			EnvFile:        source.Deployment.EnvFile,
			InheritEnv:     source.Deployment.InheritEnv,
			Port:           source.Deployment.RequestedPort,
			HealthPath:     source.HealthPath,
			MCPPath:        source.MCPPath,
			SourceRevision: source.SourceRevision,
		}
		if h.overrides != nil {
			if overrides := h.overrides.Get(source.ID); overrides != nil && len(*overrides) > 0 {
				source.EnvOverrides = *overrides
				// Secret references are resolved here, at the last moment before
				// the child is spawned. A failed preparation prevents replacement
				// of the existing child, and is reported against that service.
				resolved, err := envoverrides.Apply(spec.Env, *overrides)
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
		desired = append(desired, localprocess.Source{
			ServiceID: source.ID, Spec: spec, Enabled: true,
			PreparationError: nextErrors[source.ID],
		})
	}
	// Preparing a source can install dependencies for minutes. Publish discovery
	// before that work so the catalog can show the service as starting.
	h.mu.Lock()
	hasNewSource := false
	for id := range sources {
		if _, known := h.sources[id]; !known {
			hasNewSource = true
			break
		}
	}
	h.sources = sources
	h.localErrors = nextErrors
	h.mu.Unlock()
	// Preparation can take minutes. Refresh the catalog now so a newly found
	// service appears as starting before the supervisor reports it ready.
	if hasNewSource {
		if refresh := h.catalogRefresh(); refresh != nil {
			if refreshErr := refresh(); refreshErr != nil {
				slog.Warn("[source-discovery] refreshing discovered sources failed; ready-state synchronization will retry", "error", refreshErr)
			}
		}
	}

	// A healthy source becomes routable and visible immediately. Reconcile still
	// receives the complete desired set, so the supervisor can stop removed MCPs
	// without treating an unstarted sibling as removed.
	var active []localprocess.Source
	if progressive, ok := h.supervisor.(interface {
		ReconcileWithProgress(context.Context, []localprocess.Source, func(localprocess.Source)) ([]localprocess.Source, error)
	}); ok {
		active, err = progressive.ReconcileWithProgress(ctx, desired, func(source localprocess.Source) {
			if ctx.Err() != nil {
				return
			}
			config := localSourceServerConfig(source, sources[source.ServiceID])
			h.mu.Lock()
			h.generations[source.ServiceID] = source.Generation
			ready := make(map[string]contracts.McpServerConfig, len(h.configs)+1)
			for id, current := range h.configs {
				if _, exists := sources[id]; exists {
					ready[id] = current
				}
			}
			ready[source.ServiceID] = config
			h.configs = ready
			h.mu.Unlock()
			if publishErr := h.publishState(ctx, sources, ready); publishErr != nil {
				slog.Warn("[source-discovery] publishing ready source failed; final synchronization will retry",
					"service", source.ServiceID, "error", publishErr)
			}
		})
	} else {
		active, err = h.supervisor.Reconcile(ctx, desired)
	}
	if err != nil {
		return nil, fmt.Errorf("reconciling local sources: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	configs := make(map[string]contracts.McpServerConfig, len(active))
	generations := make(map[string]string, len(active))
	for _, source := range active {
		configs[source.ServiceID] = localSourceServerConfig(source, sources[source.ServiceID])
		generations[source.ServiceID] = source.Generation
	}

	h.mu.Lock()
	h.generations = generations
	h.configs = configs
	h.mu.Unlock()

	return configs, h.publishState(ctx, sources, configs)
}

func localSourceServerConfig(source localprocess.Source, discovered mcpsource.LocalService) contracts.McpServerConfig {
	return contracts.McpServerConfig{
		DisplayName: configvalue.FirstNonEmpty(discovered.DisplayName, source.ServiceID),
		Transport:   "http",
		URL:         source.URL,
		Enabled:     true,
		Expose:      true,
	}
}
