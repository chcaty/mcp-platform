package deploy

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/platform"
	"github.com/mcp-platform/manager/internal/runtime"
)

// applyDeployResourceOverride applies deploy-time resource overrides on top of
// an mcp.yaml-declared runtime spec. Default limits are applied first when the
// spec declares none; each override field then wins. Mirrors applyResourceOverride.
func applyDeployResourceOverride(runtimeSpec contracts.McpRuntimeSpec, override *contracts.McpDockerResources) contracts.McpRuntimeSpec {
	if override == nil && runtimeSpec.Docker != nil && runtimeSpec.Docker.Resources != nil {
		return runtimeSpec
	}
	docker := contracts.McpDockerRuntime{}
	if runtimeSpec.Docker != nil {
		docker = *runtimeSpec.Docker
	}
	base := runtime.DefaultDeployResources()
	if docker.Resources != nil {
		base = *docker.Resources
	}
	if override != nil {
		if override.CPUs != 0 {
			base.CPUs = override.CPUs
		}
		if override.Memory != "" {
			base.Memory = override.Memory
		}
	}
	docker.Resources = &base
	result := runtimeSpec
	result.Docker = &docker
	return result
}

// applyDeployVolumeSizeOverride applies deploy-time PVC size overrides on top of
// an mcp.yaml-declared runtime spec. Only the volumes the operator named are
// touched; every other volume keeps its declared size (or the platform default
// at manifest-build time). A name the manifest does not declare is ignored,
// because the override travels with a deploy request that may predate a manifest
// edit. Mirrors applyVolumeSizeOverride.
func applyDeployVolumeSizeOverride(runtimeSpec contracts.McpRuntimeSpec, volumeSizes contracts.DeploymentVolumeSizes) contracts.McpRuntimeSpec {
	if len(volumeSizes) == 0 || runtimeSpec.Docker == nil || len(runtimeSpec.Docker.Volumes) == 0 {
		return runtimeSpec
	}
	volumes := make(map[string]contracts.McpVolumeSpec, len(runtimeSpec.Docker.Volumes))
	for name, spec := range runtimeSpec.Docker.Volumes {
		size, overridden := volumeSizes[name]
		if !overridden || size == "" {
			volumes[name] = spec
			continue
		}
		// Read the path through the accessor so a legacy bare-path declaration
		// picks up the override as well.
		volumes[name] = contracts.McpVolumeSpec{Path: spec.MountPath(), Size: size}
	}
	docker := *runtimeSpec.Docker
	docker.Volumes = volumes
	result := runtimeSpec
	result.Docker = &docker
	return result
}

// applyDeploymentRuntimeOverrides layers deploy-time storage and environment
// edits over the repository declaration. Mirrors applyDeploymentOverrides.
func applyDeploymentRuntimeOverrides(
	runtimeSpec contracts.McpRuntimeSpec,
	resources *contracts.McpDockerResources,
	envOverrides contracts.DeploymentEnvOverrides,
	volumeSizes contracts.DeploymentVolumeSizes,
) contracts.McpRuntimeSpec {
	next := applyDeployResourceOverride(applyDeployVolumeSizeOverride(runtimeSpec, volumeSizes), resources)
	if len(envOverrides) == 0 {
		return next
	}
	env := make(map[string]string, len(next.Env)+len(envOverrides))
	for name, value := range next.Env {
		env[name] = value
	}
	for name, override := range envOverrides {
		switch override.Kind {
		case "remove":
			delete(env, name)
		case "literal":
			env[name] = override.Value
		default:
			env[name] = override.SecretRef
		}
	}
	if len(env) == 0 {
		next.Env = nil
	} else {
		next.Env = env
	}
	return next
}

// resolveDeploymentRuntimeSecrets resolves secret references only for the
// driver call; persisted state keeps references. Mirrors resolveRuntimeSecrets.
func resolveDeploymentRuntimeSecrets(
	runtimeSpec contracts.McpRuntimeSpec,
	envOverrides contracts.DeploymentEnvOverrides,
) (contracts.McpRuntimeSpec, error) {
	names := make([]string, 0, len(envOverrides))
	for name, override := range envOverrides {
		if override.Kind == "secret" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return runtimeSpec, nil
	}
	sort.Strings(names)
	env := make(map[string]string, len(runtimeSpec.Env)+len(names))
	for name, value := range runtimeSpec.Env {
		env[name] = value
	}
	for _, name := range names {
		value, err := platform.ReadSecret(envOverrides[name].SecretRef)
		if err != nil {
			return runtimeSpec, err
		}
		env[name] = value
	}
	result := runtimeSpec
	result.Env = env
	return result, nil
}

// deploymentConfigRevisionHash is the sha256 of the image and the canonical
// runtime spec, used to decide whether a rebuild must reconnect the gateway.
// Mirrors deploymentConfigRevision, but hashes canonical JSON so the value is
// deterministic across Go map iteration order.
func deploymentConfigRevisionHash(image string, runtimeSpec contracts.McpRuntimeSpec) string {
	hash := sha256.New()
	_, _ = hash.Write([]byte(image))
	_, _ = hash.Write([]byte{0})
	_, _ = hash.Write([]byte(contracts.CanonicalJSON(runtimeSpec)))
	return hex.EncodeToString(hash.Sum(nil))
}

// cloneDeploymentEnvOverrides deep-copies an override map.
func cloneDeploymentEnvOverrides(source contracts.DeploymentEnvOverrides) contracts.DeploymentEnvOverrides {
	if len(source) == 0 {
		return nil
	}
	result := make(contracts.DeploymentEnvOverrides, len(source))
	for name, override := range source {
		result[name] = override
	}
	return result
}

// cloneDeploymentEndpoints copies an endpoint slice.
func cloneDeploymentEndpoints(source []contracts.McpEndpoint) []contracts.McpEndpoint {
	if len(source) == 0 {
		return nil
	}
	result := make([]contracts.McpEndpoint, len(source))
	copy(result, source)
	return result
}
