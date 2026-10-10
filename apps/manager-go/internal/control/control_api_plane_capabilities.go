package control

import (
	"net/http"

	"github.com/mcp-platform/manager/internal/platform"
)

// apiCapabilityError is the 409 body for a route the hosting mode cannot serve.
type apiCapabilityError struct {
	Error      string `json:"error"`
	Code       string `json:"code"`
	Mode       string `json:"mode"`
	Capability string `json:"capability"`
}

// apiFallbackCapabilities derives capabilities when the control plane carries
// no resolved hosting mode (the TypeScript fallback for an absent
// `hostingMode`). The git-only subsystems decide whether this Manager is a
// control-plane deployment.
func (api *ControlAPI) apiFallbackCapabilities() platform.Capabilities {
	control := false
	if api.plane != nil {
		control = api.plane.Deployments() != nil || api.plane.Builds() != nil ||
			api.plane.Pipelines() != nil || api.plane.Catalog() != nil
	}
	return platform.Capabilities{
		LocalSupervisor: !control,
		Repositories:    control,
		Builds:          control,
		Deployments:     control,
		Pipelines:       control,
		RuntimeInfra:    control,
	}
}

// apiCapabilities returns the resolved capabilities of this Manager.
func (api *ControlAPI) apiCapabilities() platform.Capabilities {
	if api.plane != nil {
		if hosting := api.plane.Hosting(); hosting.Mode != "" {
			return hosting.Capabilities
		}
	}
	return api.apiFallbackCapabilities()
}

// apiHostingMode names the hosting mode for capability errors and /api/settings/mode.
func (api *ControlAPI) apiHostingMode() string {
	if api.plane != nil {
		if hosting := api.plane.Hosting(); hosting.Mode != "" {
			return string(hosting.Mode)
		}
	}
	if api.apiFallbackCapabilities().Repositories {
		return string(platform.HostingGit)
	}
	return string(platform.HostingLocal)
}

// apiHostingInfo returns the resolved hosting mode, or the TypeScript fallback
// object when the control plane carries none.
func (api *ControlAPI) apiHostingInfo() platform.HostingModeInfo {
	if api.plane != nil {
		if hosting := api.plane.Hosting(); hosting.Mode != "" {
			return hosting
		}
	}
	capabilities := api.apiFallbackCapabilities()
	return platform.HostingModeInfo{
		Mode:                  platform.HostingMode(api.apiHostingMode()),
		DetectedBy:            "auto",
		LocalSourcesEnabled:   false,
		RuntimeControlEnabled: capabilities.Repositories,
		Capabilities:          capabilities,
	}
}

// apiCapability names one capability the hosting mode may or may not serve.
//
// It is a type rather than a bare string because the string is the only thing a
// `switch` can silently fail to match: a typo used to fall into a `default` that
// reported the capability as available, which skips the gate instead of failing.
type apiCapability string

const (
	capabilityRepositories          apiCapability = "repositories"
	capabilityBuilds                apiCapability = "builds"
	capabilityDeployments           apiCapability = "deployments"
	capabilityPipelines             apiCapability = "pipelines"
	capabilityRuntimeInfrastructure apiCapability = "runtimeInfrastructure"
)

// apiGate answers 409 when the hosting mode cannot serve a capability, exactly
// like the TypeScript server's capability check. It returns true when the
// request has been answered.
func (api *ControlAPI) apiGate(w http.ResponseWriter, capability apiCapability) bool {
	capabilities := api.apiCapabilities()
	available := false
	switch capability {
	case capabilityRepositories:
		available = capabilities.Repositories
	case capabilityBuilds:
		available = capabilities.Builds
	case capabilityDeployments:
		available = capabilities.Deployments
	case capabilityPipelines:
		available = capabilities.Pipelines
	case capabilityRuntimeInfrastructure:
		available = capabilities.RuntimeInfra
	default:
		// Fail closed: a capability this build does not know is not one this
		// deployment can be trusted to serve, and the 409 names it so the mistake
		// is visible instead of silently skipping the gate.
		available = false
	}
	if available {
		return false
	}
	mode := api.apiHostingMode()
	apiWriteJSON(w, http.StatusConflict, apiCapabilityError{
		Error:      "Capability " + string(capability) + " is unavailable in " + mode + " hosting mode",
		Code:       "PLATFORM_CAPABILITY_UNAVAILABLE",
		Mode:       mode,
		Capability: string(capability),
	})
	return true
}

// apiSubsystemUnavailable answers 503 for an endpoint whose subsystem the
// composition root did not wire (a reduced deployment without a database or a
// runtime provider). The TypeScript always composes every subsystem, so this is
// the Go equivalent of a capability the deployment genuinely lacks.
func (api *ControlAPI) apiSubsystemUnavailable(w http.ResponseWriter, what string) {
	apiError(w, http.StatusServiceUnavailable, what+" is not configured")
}
