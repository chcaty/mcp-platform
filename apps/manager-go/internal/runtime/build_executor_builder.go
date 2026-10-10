package runtime

import (
	"context"
	"fmt"
	"net"
	"strings"

	bkclient "github.com/moby/buildkit/client"
	mobyclient "github.com/moby/moby/client"
)

// buildkitConnection is one open gateway connection, together with the Docker
// client that may be backing it.
//
// The embedded-BuildKit case dials the daemon, so the connection owns a second
// client that a bare *bkclient.Client could not close. One Close covers both.
type buildkitConnection struct {
	client *bkclient.Client
	docker *mobyclient.Client
}

// Close releases the gateway connection and, when present, the Docker client.
func (c *buildkitConnection) Close() {
	if c == nil {
		return
	}
	if c.client != nil {
		_ = c.client.Close()
	}
	if c.docker != nil {
		_ = c.docker.Close()
	}
}

// Status reports whether the configured image builder is usable.
//
// `docker buildx inspect` used to answer this, and it could not be trusted: it
// exited 0 while printing `Status: inactive` for an unreachable endpoint. The
// gateway protocol has no such ambiguity — client.New never dials, and the
// explicit Info round trip is what proves buildkitd is actually serving.
func (e *buildkitBuildExecutor) Status(ctx context.Context) (BuildkitStatus, error) {
	status := BuildkitStatus{Builder: e.builderName()}
	connection, err := e.connect(ctx)
	if err != nil {
		status.Error = err.Error()
		return status, nil
	}
	defer connection.Close()

	info, err := connection.client.Info(ctx)
	if err != nil {
		// Wait distinguishes "not reachable yet" from "answered but broken",
		// and carries the actionable message when the daemon is simply absent.
		if waitErr := connection.client.Wait(ctx); waitErr != nil {
			status.Error = fmt.Sprintf("BuildKit at %s is not serving builds: %v", e.endpoint(), waitErr)
			return status, nil
		}
		status.Error = err.Error()
		return status, nil
	}
	status.Available = true
	status.Detail = buildkitDetail(e.endpoint(), info)
	return status, nil
}

// buildkitDetail summarises the builder for the status strip.
func buildkitDetail(endpoint string, info *bkclient.Info) string {
	parts := []string{"endpoint: " + endpoint, "status: running"}
	if info != nil {
		version := strings.TrimSpace(info.BuildkitVersion.Version)
		if version == "" {
			version = strings.TrimSpace(info.BuildkitVersion.Package)
		}
		if version != "" {
			parts = append(parts, "buildkit: "+version)
		}
		if dockerfile := strings.TrimSpace(info.BuildkitVersion.DockerfileVersion); dockerfile != "" {
			parts = append(parts, "dockerfile: "+dockerfile)
		}
	}
	return strings.Join(parts, " · ")
}

// connect opens the gateway client for the configured endpoint.
func (e *buildkitBuildExecutor) connect(ctx context.Context) (*buildkitConnection, error) {
	if e.address != "" {
		client, err := bkclient.New(ctx, e.address)
		if err != nil {
			return nil, fmt.Errorf("connecting to BuildKit at %s: %w", e.address, err)
		}
		return &buildkitConnection{client: client}, nil
	}
	return newEmbeddedBuildkitClient(ctx)
}

// newEmbeddedBuildkitClient connects to the BuildKit embedded in the local
// Docker daemon, over the daemon's /grpc hijack endpoint.
//
// This is the no-BUILDKIT_ADDRESS case: a deployment that runs no separate
// buildkitd. It is exactly what `docker buildx build` did with its default
// builder, so an installation that never set BUILDKIT_ADDRESS keeps building.
func newEmbeddedBuildkitClient(ctx context.Context) (*buildkitConnection, error) {
	docker, err := mobyclient.New(mobyclient.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("create docker client for the embedded BuildKit: %w", err)
	}
	client, err := bkclient.New(ctx, "", bkclient.WithContextDialer(
		func(dialCtx context.Context, _ string) (net.Conn, error) {
			// "h2c": the daemon speaks HTTP/2 cleartext on /grpc.
			return docker.DialHijack(dialCtx, "/grpc", "h2c", nil)
		}))
	if err != nil {
		_ = docker.Close()
		return nil, fmt.Errorf("connecting to the Docker daemon's embedded BuildKit: %w", err)
	}
	return &buildkitConnection{client: client, docker: docker}, nil
}
