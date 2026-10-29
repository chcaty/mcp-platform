package local

import (
	"maps"
	"slices"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/configvalue"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	mcpsource "github.com/mcp-platform/manager/internal/source"
)

// Sources returns the last discovered set, keyed by service id.
func (h *Host) Sources() map[string]mcpsource.LocalService {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return cloneSourceMap(h.sources)
}

// Configs returns the last reconciled per-source server configs.
func (h *Host) Configs() map[string]contracts.McpServerConfig {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return cloneConfigMap(h.configs)
}

// Routes returns each ready service with the identity of its running child.
// The Gateway must rediscover capabilities after a restart even if the endpoint
// did not change. Read configuration and generation in one atomic snapshot.
func (h *Host) Routes() map[string]contracts.RouteServerEntry {
	h.mu.RLock()
	defer h.mu.RUnlock()
	routes := make(map[string]contracts.RouteServerEntry, len(h.configs))
	for id, config := range h.configs {
		if !config.Enabled {
			continue
		}
		routes[id] = contracts.RouteServerEntry{
			DisplayName:        configvalue.FirstNonEmpty(config.DisplayName, id),
			URL:                config.URL,
			Transport:          config.Transport,
			Expose:             config.Expose,
			Headers:            maps.Clone(config.Headers),
			CapabilityRevision: h.generations[id],
		}
	}
	return routes
}

func cloneSourceMap(sources map[string]mcpsource.LocalService) map[string]mcpsource.LocalService {
	cloned := make(map[string]mcpsource.LocalService, len(sources))
	for id, source := range sources {
		cloned[id] = cloneDiscoveredSource(source)
	}
	return cloned
}

func cloneDiscoveredSource(source mcpsource.LocalService) mcpsource.LocalService {
	cloned := source
	cloned.Metadata = contracts.CloneMCPMetadata(source.Metadata)
	cloned.Deployment.StartCommand = slices.Clone(source.Deployment.StartCommand)
	cloned.Deployment.Env = maps.Clone(source.Deployment.Env)
	cloned.Deployment.InheritEnv = slices.Clone(source.Deployment.InheritEnv)
	cloned.EnvOverrides = maps.Clone(source.EnvOverrides)
	return cloned
}

func cloneConfigMap(configs map[string]contracts.McpServerConfig) map[string]contracts.McpServerConfig {
	cloned := make(map[string]contracts.McpServerConfig, len(configs))
	for id, config := range configs {
		cloned[id] = mcpstate.CloneConfig(config)
	}
	return cloned
}

// ServiceError returns the last reconcile error of one service, or nil.
//
// Both sources are consulted: the supervisor's own start failure, and a failure
// this host detected first (an unresolvable environment secret).
func (h *Host) ServiceError(serviceID string) error {
	h.mu.RLock()
	local := h.localErrors[serviceID]
	h.mu.RUnlock()
	if local != nil {
		return local
	}
	if h.supervisor == nil {
		return nil
	}
	return h.supervisor.ReconcileError(serviceID)
}

func (h *Host) discoveryError() error {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.discoveryFailure
}
