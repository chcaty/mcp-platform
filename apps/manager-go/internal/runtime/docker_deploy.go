package runtime

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	mobyclient "github.com/moby/moby/client"
)

// Deploy pulls the image when needed, (re)creates the container, waits for its
// health probe and returns the downstream URL the Gateway should dial.
func (d *DockerDriver) Deploy(ctx context.Context, input DeployInput) (DeployResult, error) {
	log := logSink(input.OnLog)
	name := dockerContainerName(input.ID)
	network := strings.TrimSpace(input.Network)
	if network == "" {
		network = d.network
	}
	if err := d.ensureNetwork(ctx, network, log); err != nil {
		return DeployResult{}, err
	}

	// Resume-from-failure: when a retry finds a container of the SAME image
	// already running, the previous attempt died during the health gate — do not
	// pull/restart it, just keep waiting where it stopped.
	if input.Resume {
		existing, err := d.inspectInstance(ctx, name)
		if err != nil {
			return DeployResult{}, err
		}
		sameRevision := input.ConfigRevision == "" || existing.configRevision == input.ConfigRevision
		knownInstance := input.ResumeContainerID != "" && existing.containerID == input.ResumeContainerID
		sameImage := existing.image == input.Image
		if !sameImage && existing.running && (sameRevision || knownInstance) {
			if pinned := pinnedImageDigest(input.Image); pinned != "" {
				sameImage = d.deployedImageDigest(ctx, existing.containerID, existing.image) == pinned
			}
		}
		if existing.running && sameImage && (sameRevision || knownInstance) {
			log(fmt.Sprintf("[deploy] resume: %s already running %s, skipping pull/restart and re-checking health", name, input.Image))
			return d.finishDeployment(ctx, input, name, existing.containerID, log)
		}
		log("[deploy] resume: no runnable container of the same image to resume, using the normal path")
	}

	log("[deploy] image " + input.Image)
	if d.imageExists(ctx, input.Image) {
		log("[deploy] image already present")
	} else if err := d.pullWithRetry(ctx, input.Image, log); err != nil {
		return DeployResult{}, err
	}

	log("[deploy] removing any previous container " + name)
	if err := d.removeContainer(ctx, name); err != nil {
		return DeployResult{}, err
	}

	options, err := dockerCreateOptions(input, name, network)
	if err != nil {
		return DeployResult{}, err
	}
	log("[deploy] starting container " + name)
	created, err := d.client.ContainerCreate(ctx, options)
	if err != nil {
		return DeployResult{}, fmt.Errorf("docker create failed for %s: %w", name, err)
	}
	if _, err := d.client.ContainerStart(ctx, created.ID, mobyclient.ContainerStartOptions{}); err != nil {
		return DeployResult{}, fmt.Errorf("docker start failed for %s: %w", name, err)
	}
	return d.finishDeployment(ctx, input, name, created.ID, log)
}

// finishDeployment is the shared tail of a deploy: resolve the container
// address, wait for the health gate and build the downstream URL.
func (d *DockerDriver) finishDeployment(ctx context.Context, input DeployInput, name, containerID string, log func(string)) (DeployResult, error) {
	address := d.containerAddress(ctx, name)
	if address == "" {
		return DeployResult{}, fmt.Errorf("container %s has no reachable address on network %s", name, input.Network)
	}
	log(fmt.Sprintf("[deploy] container %s running at %s", truncateID(containerID), address))

	healthPath := input.Runtime.HealthPath
	if healthPath == "" {
		healthPath = "/health"
	}
	healthURL := fmt.Sprintf("http://%s:%d%s", address, input.Runtime.Port, healthPath)
	if !d.waitUntilHealthy(ctx, healthURL, log) {
		return DeployResult{}, fmt.Errorf("container %s did not become healthy at %s", name, healthURL)
	}

	url := internalURL(fmt.Sprintf("http://%s:%d", address, input.Runtime.Port), input.Runtime)
	log("[deploy] healthy at " + url)
	digest := d.deployedImageDigest(ctx, containerID, input.Image)
	if digest == "" {
		log("[deploy] runtime did not report a registry manifest digest; future recovery uses the recorded image tag")
	}
	return DeployResult{ContainerID: containerID, InternalURL: url, Digest: digest}, nil
}

// removeContainer force-removes a container, treating "already gone" as success:
// replacing an instance is the first step of every deploy and must stay safe to
// repeat.
func (d *DockerDriver) removeContainer(ctx context.Context, name string) error {
	_, err := d.client.ContainerRemove(ctx, name, mobyclient.ContainerRemoveOptions{Force: true})
	if err == nil || isDockerNotFound(err) {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return fmt.Errorf("remove Docker container %s: %w", name, err)
}

// pullWithRetry pulls an image, retrying transient registry failures with a
// short backoff.
//
// ImagePull only returns once the response headers arrive: the transfer itself
// happens while the body is drained, so a pull is not finished until Wait
// succeeds. A pull left half-read would abort the transfer and poison the
// connection for the next attempt.
func (d *DockerDriver) pullWithRetry(ctx context.Context, image string, log func(string)) error {
	attempts := d.pullRetries + 1
	lastError := ""
	for attempt := 1; attempt <= attempts; attempt++ {
		if attempt == 1 {
			log(fmt.Sprintf("[deploy] pulling image from registry: %s…", image))
		} else {
			log(fmt.Sprintf("[deploy] pull failed (%s); retrying %d/%d…", lastError, attempt-1, d.pullRetries))
		}
		if err := d.pull(ctx, image); err != nil {
			lastError = err.Error()
			if attempt < attempts && !sleepContext(ctx, d.pullRetryDelay) {
				break
			}
			continue
		}
		log("[deploy] image pulled")
		return nil
	}
	return fmt.Errorf("failed to pull %s after %d attempts: %s", image, attempts, lastError)
}

// pull performs one image pull and waits for it to complete.
func (d *DockerDriver) pull(ctx context.Context, image string) error {
	response, err := d.client.ImagePull(ctx, image, mobyclient.ImagePullOptions{
		RegistryAuth: dockerRegistryAuth(image),
	})
	if err != nil {
		return err
	}
	defer func() { _ = response.Close() }()
	if err := response.Wait(ctx); err != nil {
		return err
	}
	return nil
}

// waitUntilHealthy polls the health URL until it answers or the deadline
// passes. It reports false on timeout or context cancellation.
func (d *DockerDriver) waitUntilHealthy(ctx context.Context, url string, log func(string)) bool {
	deadline := time.Now().Add(d.healthTimeout)
	started := time.Now()
	log(fmt.Sprintf("[deploy] waiting for health %s…", url))
	lastNotice := time.Duration(0)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return false
		}
		if d.probe(ctx, url, 2*time.Second) {
			return true
		}
		if !sleepContext(ctx, d.pollInterval) {
			return false
		}
		elapsed := time.Since(started)
		if elapsed-lastNotice >= 10*time.Second {
			lastNotice = elapsed
			log(fmt.Sprintf("[deploy] still waiting for health (%ds)…", int(elapsed.Seconds())))
		}
	}
	return false
}

// ensureNetwork creates the deployment network when it does not exist yet.
func (d *DockerDriver) ensureNetwork(ctx context.Context, network string, log func(string)) error {
	if network == "" {
		return nil
	}
	if _, err := d.client.NetworkInspect(ctx, network, mobyclient.NetworkInspectOptions{}); err == nil {
		return nil
	} else if !isDockerNotFound(err) {
		return fmt.Errorf("inspect docker network %s: %w", network, err)
	}
	log("[deploy] creating network " + network)
	_, err := d.client.NetworkCreate(ctx, network, mobyclient.NetworkCreateOptions{Driver: "bridge"})
	if err != nil {
		// Two deploys racing on the same fresh network: the loser sees the
		// winner's network as a name conflict, which is success.
		if isDockerConflict(err) {
			log("[deploy] network " + network + " was created concurrently")
			return nil
		}
		return fmt.Errorf("failed to create docker network %s: %w", network, err)
	}
	log("[deploy] network " + network + " ready")
	return nil
}

// defaultDockerProbe performs the deploy health probe with a plain HTTP GET.
func defaultDockerProbe(ctx context.Context, url string, timeout time.Duration) bool {
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(probeCtx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	return response.StatusCode >= 200 && response.StatusCode < 400
}
