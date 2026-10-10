package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/distribution/reference"
	"github.com/docker/cli/cli/config"
	"github.com/docker/cli/cli/config/configfile"
	"github.com/docker/go-units"
	"github.com/mcp-platform/contracts"
	"github.com/moby/moby/api/types/container"
	mobyclient "github.com/moby/moby/client"
)

// dockerAPI is the slice of the Docker Engine API the runtime driver uses.
//
// It is an interface rather than the concrete *mobyclient.Client so the driver
// can be exercised without a daemon. It replaces the CLI-shaped seam the driver
// used before (`dockerCommandRunner`, which returned an exit code and captured
// output): the SDK now returns typed values and typed errors, so the seam is the
// API calls themselves.
type dockerAPI interface {
	NetworkInspect(ctx context.Context, networkID string, options mobyclient.NetworkInspectOptions) (mobyclient.NetworkInspectResult, error)
	NetworkCreate(ctx context.Context, name string, options mobyclient.NetworkCreateOptions) (mobyclient.NetworkCreateResult, error)
	ImageInspect(ctx context.Context, imageID string, inspectOpts ...mobyclient.ImageInspectOption) (mobyclient.ImageInspectResult, error)
	ImagePull(ctx context.Context, refStr string, options mobyclient.ImagePullOptions) (mobyclient.ImagePullResponse, error)
	ContainerInspect(ctx context.Context, containerID string, options mobyclient.ContainerInspectOptions) (mobyclient.ContainerInspectResult, error)
	ContainerCreate(ctx context.Context, options mobyclient.ContainerCreateOptions) (mobyclient.ContainerCreateResult, error)
	ContainerStart(ctx context.Context, containerID string, options mobyclient.ContainerStartOptions) (mobyclient.ContainerStartResult, error)
	ContainerRemove(ctx context.Context, containerID string, options mobyclient.ContainerRemoveOptions) (mobyclient.ContainerRemoveResult, error)
	ContainerLogs(ctx context.Context, containerID string, options mobyclient.ContainerLogsOptions) (mobyclient.ContainerLogsResult, error)
	VolumeRemove(ctx context.Context, volumeID string, options mobyclient.VolumeRemoveOptions) (mobyclient.VolumeRemoveResult, error)
	Close() error
}

// Interface assertion: the real Engine client satisfies the driver's seam.
var _ dockerAPI = (*mobyclient.Client)(nil)

// newDockerClient builds the Engine API client from the environment, exactly the
// way the `docker` CLI did: DOCKER_HOST, DOCKER_API_VERSION, DOCKER_CERT_PATH
// and DOCKER_TLS_VERIFY, defaulting to the local unix socket. API version
// negotiation is on by default, because the daemon may be older or newer than
// this client.
//
// No connection is opened here; the first request dials.
func newDockerClient() (dockerAPI, error) {
	client, err := mobyclient.New(mobyclient.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("create docker client: %w", err)
	}
	return client, nil
}

// isDockerNotFound reports whether an Engine error means "that object does not
// exist".
//
// Errors are classified, never string-matched: the SDK maps a 404 onto
// containerd's errdefs sentinel, and its own client-side guard returns an error
// implementing the older `NotFound()` interface. containerd's helper checks
// both, so a missing container is a normal reading rather than a failure.
func isDockerNotFound(err error) bool {
	return cerrdefs.IsNotFound(err)
}

// isDockerConflict reports whether an Engine error means "that object already
// exists" — the answer two deploys racing on the same fresh network get.
func isDockerConflict(err error) bool {
	return cerrdefs.IsConflict(err)
}

// dockerContainerName is the deterministic container name for a deployment id:
// always prefixed so MCP containers are easy to identify and filter
// (`docker ps -f name=mcp-`).
func dockerContainerName(id string) string { return "mcp-" + id }

// dockerVolumeBinds renders the declared volumes as Engine bind strings, in a
// deterministic order.
//
// Every volume is named by dockerVolumeName, so two MCPs that declare the same
// volume key never share storage, and neither do two MCPs whose ids and volume
// keys are split differently (`shop` + `db-data` vs `shop-db` + `data`). The
// Kubernetes driver composes its PVC names the same way
// (`k8sVolumeClaimName`). A volume an older release created under the bare key
// is left untouched — migrate it by hand if needed.
func dockerVolumeBinds(id string, volumes map[string]contracts.McpVolumeSpec) []string {
	if len(volumes) == 0 {
		return nil
	}
	binds := make([]string, 0, len(volumes))
	for _, volumeName := range sortedKeys(volumes) {
		binds = append(binds, dockerVolumeName(id, volumeName)+":"+volumes[volumeName].MountPath())
	}
	return binds
}

// dockerVolumeName is the deterministic Docker volume name for one declared
// volume of one deployment: `mcp-<id>-<volume>-<8 hex of sha256(volume)>`.
//
// Joining the id and the volume key with the same separator both of them may
// contain is not injective on its own: manifest ids may hold `-` and so may
// volume keys, so ("shop", "db-data") and ("shop-db", "data") would both compose
// `mcp-shop-db-data` and share one volume — deleting either instance with
// `?purgeStorage=true` would then destroy the other's data. The trailing digest
// makes the composition injective: equal names imply equal trailing 8 hex,
// which (barring a sha256 collision) implies an equal volume key, which implies
// an equal id.
//
// The purge in docker_observation.go must use this same helper: composing the
// name a second time by hand is exactly how the two paths drift apart.
func dockerVolumeName(id, volumeName string) string {
	digest := sha256.Sum256([]byte(volumeName))
	return "mcp-" + id + "-" + volumeName + "-" + hex.EncodeToString(digest[:4])
}

// dockerResourceLimits renders the declared Docker resource limits as Engine
// limits. A zero CPU count and an empty memory value are "unset", matching the
// omitempty JSON contract.
//
// The CLI took human-readable strings (`--cpus 0.5 --memory 512m`); the API
// takes NanoCPUs and bytes, so the same strings the Console already accepts are
// parsed here instead of being handed to a binary that no longer exists.
func dockerResourceLimits(resources *contracts.McpDockerResources) (container.Resources, error) {
	if resources == nil {
		return container.Resources{}, nil
	}
	limits := container.Resources{}
	if resources.CPUs != 0 {
		if resources.CPUs < 0 {
			return limits, fmt.Errorf("invalid cpu limit %v: must not be negative", resources.CPUs)
		}
		limits.NanoCPUs = int64(resources.CPUs * 1e9)
	}
	if memory := strings.TrimSpace(resources.Memory); memory != "" {
		bytes, err := units.RAMInBytes(memory)
		if err != nil {
			return limits, fmt.Errorf("invalid memory limit %q: %w", memory, err)
		}
		limits.Memory = bytes
	}
	return limits, nil
}

// loadDockerConfig loads the Docker CLI's config.json, honouring DOCKER_CONFIG.
//
// It is the single source of registry credentials for both paths that need
// them: image pulls for deployments (dockerRegistryAuth) and pushes performed by
// BuildKit (the session auth provider the build executor attaches).
func loadDockerConfig() *configfile.ConfigFile {
	return config.LoadDefaultConfigFile(io.Discard)
}

// dockerRegistryAuth returns the base64url-encoded X-Registry-Auth value for an
// image reference, read from the Docker CLI's own config.json.
//
// DOCKER_CONFIG still points the Manager at a mounted `config.json`, and that
// file is where a private registry's credentials live. Reading it through
// docker/cli's loader keeps credential helpers, `credsStore` and the historical
// `https://index.docker.io/v1/` key working exactly as they did when the pull
// was performed by the docker CLI. An unconfigured registry yields "", which the
// Engine reads as an anonymous pull.
func dockerRegistryAuth(image string) string {
	named, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return ""
	}
	authConfig, err := loadDockerConfig().GetAuthConfig(reference.Domain(named))
	if err != nil {
		return ""
	}
	if authConfig.Username == "" && authConfig.Password == "" && authConfig.IdentityToken == "" {
		return ""
	}
	encoded, err := json.Marshal(authConfig)
	if err != nil {
		return ""
	}
	return base64.URLEncoding.EncodeToString(encoded)
}

// containerAddress returns the first usable IP a container holds on any network.
//
// Networks are walked in name order so the answer is stable: the CLI's
// `{{range .NetworkSettings.Networks}}` template iterated a map and could report
// a different network on each call.
func containerAddress(info container.InspectResponse) string {
	if info.NetworkSettings == nil {
		return ""
	}
	for _, name := range sortedKeys(info.NetworkSettings.Networks) {
		endpoint := info.NetworkSettings.Networks[name]
		if endpoint == nil || !endpoint.IPAddress.IsValid() || endpoint.IPAddress.IsUnspecified() {
			continue
		}
		return endpoint.IPAddress.String()
	}
	return ""
}

// containerLabels merges the declared labels with the platform's own markers.
func containerLabels(input DeployInput) map[string]string {
	labels := make(map[string]string, 2)
	if input.Runtime.Docker != nil {
		for key, value := range input.Runtime.Docker.Labels {
			labels[key] = value
		}
	}
	labels["mcp-platform.deployment"] = "1"
	if input.ConfigRevision != "" {
		labels["mcp-platform.config-revision"] = input.ConfigRevision
	}
	return labels
}

// containerEnvironment renders the runtime environment as the Engine's
// `KEY=value` list, sorted so the request is deterministic.
func containerEnvironment(environment map[string]string) []string {
	if len(environment) == 0 {
		return nil
	}
	values := make([]string, 0, len(environment))
	for _, key := range sortedKeys(environment) {
		values = append(values, key+"="+environment[key])
	}
	return values
}

// dockerCreateOptions renders one deployment as a container create request.
func dockerCreateOptions(input DeployInput, name, network string) (mobyclient.ContainerCreateOptions, error) {
	hostConfig := &container.HostConfig{
		RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyUnlessStopped},
	}
	if network != "" {
		hostConfig.NetworkMode = container.NetworkMode(network)
	}
	if docker := input.Runtime.Docker; docker != nil {
		hostConfig.Binds = dockerVolumeBinds(input.ID, docker.Volumes)
		limits, err := dockerResourceLimits(docker.Resources)
		if err != nil {
			return mobyclient.ContainerCreateOptions{}, err
		}
		hostConfig.Resources = limits
	}
	return mobyclient.ContainerCreateOptions{
		Name: name,
		Config: &container.Config{
			Image:  input.Image,
			Env:    containerEnvironment(input.Runtime.Env),
			Labels: containerLabels(input),
		},
		HostConfig: hostConfig,
	}, nil
}

// sortedKeys returns a map's keys in ascending order, without importing
// maps/slices at every call site.
func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
