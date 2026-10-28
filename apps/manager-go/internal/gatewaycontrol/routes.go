package gatewaycontrol

import (
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/deploy"
	"github.com/mcp-platform/manager/internal/runtime"
)

// DeploymentServerIDs returns every gateway server id a deployment expands into.
//
// A multi-endpoint deployment (mcp.yaml `runtime.endpoints`, two or more) yields
// one id per endpoint; every other deployment yields its own id. The ids are the
// ones DeploymentServerConfigs registers, so they are what the stale-endpoint
// sweeper must compare against.
func DeploymentServerIDs(deployment *contracts.Deployment) []string {
	if deployment == nil {
		return nil
	}
	if deployment.SharedEndpoints() {
		ids := make([]string, 0, len(deployment.Endpoints))
		for _, endpoint := range deployment.Endpoints {
			ids = append(ids, endpoint.ID)
		}
		return ids
	}
	return []string{deployment.ID}
}

// routeCandidate is one gateway server a deployment resolves to: its id, the
// display name to publish and the endpoint path to append to the container base
// URL. Mirrors deploymentServerCandidates in runtime/routes.ts.
type routeCandidate struct {
	id          string
	displayName string
	path        string
}

// deploymentServerCandidates expands a deployment into the servers the gateway
// should expose for it.
func deploymentServerCandidates(deployment *contracts.Deployment) []routeCandidate {
	if deployment.SharedEndpoints() {
		candidates := make([]routeCandidate, 0, len(deployment.Endpoints))
		for _, endpoint := range deployment.Endpoints {
			candidates = append(candidates, routeCandidate{
				id:          endpoint.ID,
				displayName: endpoint.DisplayName,
				path:        endpoint.Path,
			})
		}
		return candidates
	}
	return []routeCandidate{{id: deployment.ID, displayName: deployment.McpID}}
}

// DeploymentRoutes projects deployments onto gateway route entries.
//
// Only healthy deployments that publish an internal URL are routable; every
// other record is skipped. A multi-endpoint deployment contributes one entry per
// endpoint at `internalUrl + endpoint.path`, a single-endpoint deployment one
// entry at `internalUrl`.
//
// autoscalingDefaults are the platform-wide `MCP_AUTOSCALING_*` values. They are
// merged with each deployment's own `runtime.autoscaling` block so the published
// target is the *effective* one the HPA will really scale on, rather than just
// what the manifest declared.
func DeploymentRoutes(deployments []contracts.Deployment, autoscalingDefaults *contracts.McpAutoscalingSpec) map[string]contracts.RouteServerEntry {
	servers := make(map[string]contracts.RouteServerEntry)
	for index := range deployments {
		deployment := &deployments[index]
		if deployment.State != contracts.DeploymentHealthy || deployment.InternalURL == "" {
			continue
		}
		// The autoscaling target is published so the Gateway can size its
		// admission ceiling against the same number the HPA scales on.
		var target *float64
		if deployment.Runtime != nil {
			target = effectiveRouteAutoscalingTarget(*deployment.Runtime, autoscalingDefaults)
		}
		for _, candidate := range deploymentServerCandidates(deployment) {
			entry := contracts.RouteServerEntry{
				DisplayName: candidate.displayName,
				URL:         deployment.InternalURL,
				Transport:   "http",
				Expose:      true,
				// Same build identity for every endpoint of one deployment: a
				// rebuild must reconnect each endpoint even when its URL is
				// unchanged.
				CapabilityRevision: deployment.Image,
			}
			if candidate.path != "" {
				entry.URL = deploy.JoinMCPURL(deployment.InternalURL, candidate.path)
			}
			if pods := deploymentPods(deployment, candidate.path); len(pods) > 0 {
				entry.Pods = pods
			}
			if target != nil {
				entry.Autoscaling = &contracts.AutoscalingInfo{TargetActiveTasksPerReplica: target}
			}
			servers[candidate.id] = entry
		}
	}
	return servers
}

// deploymentPods resolves the directly addressable replicas of one server entry,
// or nil when the Manager has observed none.
//
// `Deployment.pods` holds each replica's *base* URL, because one replica backs
// every endpoint of a multi-endpoint MCP, so the MCP path is resolved per server
// entry here: the endpoint path for a declared endpoint, otherwise the runtime's
// gateway path. Omitting the field (rather than publishing an empty slice) is
// what keeps an un-refreshed record on the Service-URL path.
func deploymentPods(deployment *contracts.Deployment, endpointPath string) []contracts.RoutePodEntry {
	if len(deployment.Pods) == 0 || deployment.Runtime == nil {
		return nil
	}
	path := endpointPath
	if path == "" {
		path = runtime.GatewayPath(*deployment.Runtime)
	}
	pods := make([]contracts.RoutePodEntry, 0, len(deployment.Pods))
	for _, pod := range deployment.Pods {
		url := pod.URL
		if path != "" {
			url = deploy.JoinMCPURL(pod.URL, path)
		}
		pods = append(pods, contracts.RoutePodEntry{
			PodID:  pod.PodID,
			URL:    url,
			Status: pod.Status,
		})
	}
	return pods
}

// effectiveRouteAutoscalingTarget resolves the autoscaling declaration that
// actually applies to one runtime: its own mcp.yaml block first, then the
// platform-wide defaults. It returns nil when autoscaling is off, which is the
// default everywhere.
func effectiveRouteAutoscalingTarget(spec contracts.McpRuntimeSpec, defaults *contracts.McpAutoscalingSpec) *float64 {
	declared := spec.Autoscaling
	enabled := declared != nil && declared.Enabled
	if !enabled && defaults != nil {
		enabled = defaults.Enabled
	}
	if !enabled {
		return nil
	}
	target := contracts.MCPAutoscalingDefaults().TargetActiveTasksPerReplica
	if defaults != nil && defaults.TargetActiveTasksPerReplica != 0 {
		target = defaults.TargetActiveTasksPerReplica
	}
	if declared != nil && declared.TargetActiveTasksPerReplica != 0 {
		target = declared.TargetActiveTasksPerReplica
	}
	return &target
}

// CreateRoutesDocument assembles the published data-plane document. It mirrors
// createRoutesDocument in @mcp-platform/contracts/gateway-control: version 1, a
// fresh UTC generation timestamp, and no `publications` member at all when
// nothing is published.
func CreateRoutesDocument(grants []contracts.AccessGrant, claimMapping contracts.ClaimMapping,
	servers map[string]contracts.RouteServerEntry,
	publications map[string]contracts.RouteToolPublication) *contracts.RoutesDocument {
	document := &contracts.RoutesDocument{
		Version:      1,
		GeneratedAt:  time.Now().UTC().Format(time.RFC3339),
		Grants:       grants,
		ClaimMapping: claimMapping,
		Servers:      servers,
	}
	// The TypeScript createRoutesDocument() always emits `grants`, `servers`
	// and `publications`, even empty. Keep every collection non-nil so the
	// marshalled document — and therefore the routes checksum — matches.
	if document.Grants == nil {
		document.Grants = []contracts.AccessGrant{}
	}
	if document.Servers == nil {
		document.Servers = map[string]contracts.RouteServerEntry{}
	}
	if publications == nil {
		publications = map[string]contracts.RouteToolPublication{}
	}
	document.Publications = publications
	return document
}
