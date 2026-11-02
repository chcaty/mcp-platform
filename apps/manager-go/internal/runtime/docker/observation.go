package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/runtime"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	mobyclient "github.com/moby/moby/client"
)

// Remove force-removes the container backing a deployment, and — only when the
// caller opts in — the named volumes that instance declared.
func (d *Driver) Remove(ctx context.Context, id string, options runtime.RemoveOptions) error {
	name := dockerContainerName(id)
	if _, err := d.client.ContainerRemove(ctx, name, mobyclient.ContainerRemoveOptions{Force: true}); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if !isDockerNotFound(err) {
			return fmt.Errorf("remove Docker container %s: %w", name, err)
		}
	}
	if !options.PurgeStorage {
		return nil
	}
	// Volumes are named by dockerVolumeName, the same helper the create path
	// uses; only those prefixed names are removed on purpose. Volumes created
	// before that prefix existed kept the bare mcp.yaml key and were shared
	// between MCPs, so deleting one here could destroy a different instance's
	// data. Those need manual cleanup.
	//
	// A volume that is already gone is not a failure: purging is the last step of
	// a teardown and must stay safe to repeat after a partially failed one.
	var failures []error
	for _, volumeName := range options.Volumes {
		name := runtime.VolumeName(id, volumeName)
		if _, err := d.client.VolumeRemove(ctx, name, mobyclient.VolumeRemoveOptions{}); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if isDockerNotFound(err) {
				continue
			}
			failures = append(failures, fmt.Errorf("remove Docker volume %s: %w", name, err))
		}
	}
	return errors.Join(failures...)
}

// Status reports Engine liveness. Observe also verifies application readiness.
func (d *Driver) Status(ctx context.Context, id string) (runtime.Status, error) {
	info, err := d.inspect(ctx, dockerContainerName(id))
	if err != nil {
		if isDockerNotFound(err) {
			return runtime.StatusMissing, nil
		}
		return runtime.StatusError, err
	}
	return dockerRuntimeStatus(info)
}

// dockerRuntimeStatus maps an Engine container state onto the runtime
// vocabulary. Observe checks the deployment health endpoint before publishing a
// running container as ready.
func dockerRuntimeStatus(info container.InspectResponse) (runtime.Status, error) {
	if info.State == nil {
		return runtime.StatusStarting, nil
	}
	switch info.State.Status {
	case container.StateRunning:
		return runtime.StatusHealthy, nil
	case container.StateCreated, container.StateExited, container.StateDead:
		return runtime.StatusError, nil
	default:
		return runtime.StatusStarting, nil
	}
}

// ListPods reports a health-checked container as a single Pod.
//
// Docker runs exactly one replica per deployment, and the container IP *is* the
// address the Gateway already dials — the Docker driver never published a
// Service. Reporting it as a single Pod keeps the data plane bit-for-bit
// identical while giving both drivers the same snapshot shape.
//
// Running alone is insufficient: a failed deployment health gate must not
// become a ready replica during a later topology refresh.
func (d *Driver) ListPods(ctx context.Context, id string, spec contracts.McpRuntimeSpec) ([]contracts.DeploymentPod, error) {
	observation, err := d.Observe(ctx, id, spec)
	return observation.Pods, err
}

func dockerPods(id string, info container.InspectResponse, spec contracts.McpRuntimeSpec) []contracts.DeploymentPod {
	if info.State == nil || !info.State.Running {
		return nil
	}
	address := containerAddress(info)
	if address == "" {
		return nil
	}
	podID := truncateID(info.ID)
	if podID == "" {
		podID = dockerContainerName(id)
	}
	return []contracts.DeploymentPod{{PodID: podID, URL: fmt.Sprintf("http://%s:%d", address, spec.Port), Status: contracts.PodStatusReady}}
}

func (d *Driver) Observe(ctx context.Context, id string, spec contracts.McpRuntimeSpec) (runtime.Observation, error) {
	info, err := d.inspect(ctx, dockerContainerName(id))
	if isDockerNotFound(err) {
		return runtime.Observation{Status: runtime.StatusMissing}, nil
	}
	if err != nil {
		return runtime.Observation{}, err
	}
	status, err := dockerRuntimeStatus(info)
	if err != nil {
		return runtime.Observation{}, err
	}
	observation := runtime.Observation{Status: status, ContainerID: info.ID}
	if status != runtime.StatusHealthy {
		return observation, nil
	}
	address := containerAddress(info)
	if address == "" || !d.probe(ctx, deploymentHealthURL(address, spec), 2*time.Second) {
		if err := ctx.Err(); err != nil {
			return runtime.Observation{}, err
		}
		observation.Status = runtime.StatusUnhealthy
		return observation, nil
	}
	observation.InternalURL = runtime.InternalURL(fmt.Sprintf("http://%s:%d", address, spec.Port), spec)
	observation.Pods = dockerPods(id, info, spec)
	return observation, nil
}

// Logs returns the tail of the container output.
func (d *Driver) Logs(ctx context.Context, id string, options runtime.LogsOptions) (runtime.LogsResult, error) {
	lines := options.Lines
	if lines < 1 {
		lines = 300
	}
	request := mobyclient.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Tail:       strconv.Itoa(lines),
	}
	if options.Since != "" {
		request.Since = options.Since
	}
	stream, err := d.client.ContainerLogs(ctx, dockerContainerName(id), request)
	if err != nil {
		if isDockerNotFound(err) {
			// A container that does not exist is not a failure to read logs.
			return runtime.LogsResult{Missing: true}, nil
		}
		return runtime.LogsResult{}, err
	}
	defer func() { _ = stream.Close() }()

	// The Engine multiplexes stdout and stderr with an 8-byte frame header when
	// the container has no TTY — which is how every MCP is created. The raw
	// bytes are kept so a stream that does not look multiplexed (an instance
	// created by an older release with a TTY, say) still yields something
	// readable instead of a parse error.
	raw, err := io.ReadAll(stream)
	if err != nil {
		return runtime.LogsResult{}, err
	}
	var stdout, stderr bytes.Buffer
	if _, err := stdcopy.StdCopy(&stdout, &stderr, bytes.NewReader(raw)); err != nil {
		return runtime.LogsResult{Lines: runtime.SplitLogLines(string(raw))}, nil
	}
	return runtime.LogsResult{Lines: runtime.SplitLogLines(stdout.String() + stderr.String())}, nil
}

// dockerInstance is the subset of a container inspection a resume decision needs.
type dockerInstance struct {
	running        bool
	image          string
	containerID    string
	configRevision string
}

// inspect reads one container, and reports whether it exists at all.
func (d *Driver) inspect(ctx context.Context, name string) (container.InspectResponse, error) {
	result, err := d.client.ContainerInspect(ctx, name, mobyclient.ContainerInspectOptions{})
	if err != nil {
		return container.InspectResponse{}, err
	}
	return result.Container, nil
}

// inspectInstance reads whether an existing container runs and which image it
// was started with. A missing container is the zero value, which no resume
// decision accepts.
func (d *Driver) inspectInstance(ctx context.Context, name string) (dockerInstance, error) {
	info, err := d.inspect(ctx, name)
	if err != nil {
		if isDockerNotFound(err) {
			return dockerInstance{}, nil
		}
		return dockerInstance{}, fmt.Errorf("inspect Docker container %s: %w", name, err)
	}
	instance := dockerInstance{
		running:     info.State != nil && info.State.Running,
		containerID: info.ID,
	}
	if info.Config != nil {
		instance.image = info.Config.Image
		instance.configRevision = info.Config.Labels["mcp-platform.config-revision"]
	}
	return instance, nil
}

// containerAddress returns the first IP the container holds on any network.
func (d *Driver) containerAddress(ctx context.Context, name string) string {
	info, err := d.inspect(ctx, name)
	if err != nil {
		return ""
	}
	return containerAddress(info)
}

// imageExists reports whether the image is already present locally.
func (d *Driver) imageExists(ctx context.Context, image string) bool {
	_, err := d.client.ImageInspect(ctx, image)
	return err == nil
}
