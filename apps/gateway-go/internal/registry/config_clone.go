package registry

import (
	"maps"
	"slices"

	"github.com/mcp-platform/contracts"
)

// cloneRouteConfig gives the registry ownership of the configuration it
// publishes. Snapshots are read-only after publication; request paths only
// copy their top-level struct under the registry lock.
func cloneRouteConfig(config RouteConfig) RouteConfig {
	clone := config
	clone.Pods = slices.Clone(config.Pods)
	clone.Headers = maps.Clone(config.Headers)
	if config.Authentication != nil {
		authentication := *config.Authentication
		clone.Authentication = &authentication
	}
	clone.Autoscaling = cloneAutoscaling(config.Autoscaling)
	return clone
}

func cloneAutoscaling(info *contracts.AutoscalingInfo) *contracts.AutoscalingInfo {
	if info == nil {
		return nil
	}
	clone := *info
	if info.TargetActiveTasksPerReplica != nil {
		target := *info.TargetActiveTasksPerReplica
		clone.TargetActiveTasksPerReplica = &target
	}
	return &clone
}
