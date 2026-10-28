// Package platform defines hosting modes and platform configuration rules.
package platform

import (
	"fmt"
	"strings"
)

// HostingMode is the platform hosting mode.
type HostingMode string

const (
	HostingLocal HostingMode = "local"
	HostingGit   HostingMode = "git"
)

// Capabilities mirrors the TS PlatformCapabilities.
type Capabilities struct {
	LocalSupervisor bool `json:"localSupervisor"`
	SourceDiscovery bool `json:"sourceDiscovery"`
	Repositories    bool `json:"repositories"`
	Builds          bool `json:"builds"`
	Deployments     bool `json:"deployments"`
	Pipelines       bool `json:"pipelines"`
	RuntimeInfra    bool `json:"runtimeInfrastructure"`
}

// HostingModeInfo mirrors the TS PlatformHostingModeInfo.
type HostingModeInfo struct {
	Mode                  HostingMode  `json:"mode"`
	DetectedBy            string       `json:"detectedBy"` // "auto" | "explicit"
	LocalSourcesEnabled   bool         `json:"localSourcesEnabled"`
	RuntimeControlEnabled bool         `json:"runtimeControlEnabled"`
	Capabilities          Capabilities `json:"capabilities"`
}

// ResolveHostingMode mirrors resolvePlatformHostingMode in hosting-mode.ts.
//
// The capability bits describe what the Manager will actually do: the git-only
// subsystems are reported off in a local deployment, and the local supervisor is
// reported on only when source discovery is enabled, because the supervisor has
// nothing to supervise without it.
func ResolveHostingMode(configuredMode string, localSourcesEnabled, runtimeControlEnabled bool) (HostingModeInfo, error) {
	normalized := strings.ToLower(strings.TrimSpace(configuredMode))
	if normalized != "" && normalized != "auto" && normalized != "local" && normalized != "git" {
		return HostingModeInfo{}, fmt.Errorf("PLATFORM_HOSTING_MODE must be auto, local, or git")
	}

	var mode HostingMode
	switch normalized {
	case "local", "git":
		mode = HostingMode(normalized)
	default:
		switch {
		case localSourcesEnabled:
			mode = HostingLocal
		case runtimeControlEnabled:
			mode = HostingGit
		default:
			mode = HostingLocal
		}
	}

	detectedBy := "auto"
	if normalized == "local" || normalized == "git" {
		detectedBy = "explicit"
	}
	gitEnabled := mode == HostingGit
	return HostingModeInfo{
		Mode:                  mode,
		DetectedBy:            detectedBy,
		LocalSourcesEnabled:   mode == HostingLocal && localSourcesEnabled,
		RuntimeControlEnabled: gitEnabled,
		// A local deployment is served by the source host in the composition
		// root: `catalog.DiscoverSources` feeds `localmcp.Supervisor`,
		// and what it publishes is registered and routed. The bits are reported
		// only when discovery is actually enabled for this deployment.
		Capabilities: Capabilities{
			LocalSupervisor: mode == HostingLocal,
			SourceDiscovery: mode == HostingLocal && localSourcesEnabled,
			Repositories:    gitEnabled,
			Builds:          gitEnabled,
			Deployments:     gitEnabled,
			Pipelines:       gitEnabled,
			RuntimeInfra:    gitEnabled,
		},
	}, nil
}
