package localsources

import (
	"maps"
	"slices"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/mcpstate"
	"github.com/mcp-platform/manager/internal/sourcecatalog"
)

// Sources returns the last discovered set, keyed by service id.
func (h *Host) Sources() map[string]sourcecatalog.DiscoveredSource {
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

func cloneSourceMap(sources map[string]sourcecatalog.DiscoveredSource) map[string]sourcecatalog.DiscoveredSource {
	cloned := make(map[string]sourcecatalog.DiscoveredSource, len(sources))
	for id, source := range sources {
		cloned[id] = cloneDiscoveredSource(source)
	}
	return cloned
}

func cloneDiscoveredSource(source sourcecatalog.DiscoveredSource) sourcecatalog.DiscoveredSource {
	cloned := source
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
