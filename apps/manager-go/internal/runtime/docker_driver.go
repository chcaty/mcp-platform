package runtime

import (
	"context"
	"strings"
	"time"

	"github.com/mcp-platform/manager/internal/platform"
)

// DockerDriverOptions configures the Docker runtime driver.
type DockerDriverOptions struct {
	// Network is the docker network deployments join.
	Network string
	// Client overrides the Engine API client. Tests inject a fake; production
	// leaves it nil and gets the client built from the environment
	// (DOCKER_HOST and friends), exactly like the docker CLI did.
	Client dockerAPI
}

// DockerDriver is the Docker runtime driver. Instances join an internal
// user-defined network and are never published to the host; the gateway reaches
// them by container IP. Mirrors the removed apps/manager/src/runtime-agent/runtime/docker-driver.ts.
//
// It talks to the Engine over its HTTP API through the moby client. It used to
// shell out to the `docker` binary, which is what forced a full Debian userland
// (docker CLI + buildx ≈ 242 MB) into the image.
type DockerDriver struct {
	network string
	client  dockerAPI
	// probe is the HTTP health probe used for the deploy gate.
	probe func(ctx context.Context, url string, timeout time.Duration) bool

	healthTimeout  time.Duration
	pollInterval   time.Duration
	pullRetries    int
	pullRetryDelay time.Duration
}

// Interface assertion: the Docker driver implements the runtime port.
var _ Driver = (*DockerDriver)(nil)

// NewDockerDriver creates a Docker driver backed by the Engine API.
func NewDockerDriver(options DockerDriverOptions) (*DockerDriver, error) {
	client := options.Client
	if client == nil {
		built, err := newDockerClient()
		if err != nil {
			return nil, err
		}
		client = built
	}
	return &DockerDriver{
		network:        strings.TrimSpace(options.Network),
		client:         client,
		probe:          platform.ProbeHTTP,
		healthTimeout:  platform.DurationFromEnv("MCP_DEPLOY_HEALTH_TIMEOUT_MS", 120*time.Second),
		pollInterval:   time.Second,
		pullRetries:    intFromEnv("MCP_DEPLOY_PULL_RETRIES", 2),
		pullRetryDelay: platform.DurationFromEnv("MCP_DEPLOY_PULL_RETRY_DELAY_MS", 2*time.Second),
	}, nil
}

// Kind returns "docker".
func (d *DockerDriver) Kind() string { return "docker" }
