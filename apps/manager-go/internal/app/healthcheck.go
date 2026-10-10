package app

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/mcp-platform/manager/internal/bootstrap"
)

// healthcheckTimeout bounds the self-probe so a container health check can never
// hang for the whole timeout budget Docker grants it.
const healthcheckTimeout = 3 * time.Second

// CheckHealth probes the Manager's own /health endpoint and returns an error
// when it does not answer successfully.
//
// It exists so the container can be health-checked without a shell and without
// curl: the runtime image is distroless, and `HEALTHCHECK CMD ["/manager",
// "healthcheck"]` is the only probe available once no userland tooling ships.
//
// The port is the one the server *actually bound*, which the server publishes to
// bootstrap.BoundPortPath() (<MCP_DATA_DIR>/manager-bound-port) right after the
// listener is created. Re-resolving the configured port would be wrong twice
// over: Load() resolves --port/PORT/MANAGER_PORT and then falls back to
// platform.SelectAvailablePort when the requested port is taken, so the bound
// port can differ; and the healthcheck process never loaded
// <PLATFORM_ROOT>/.env, so a port configured only there would fall back to the
// 8080 default.
func CheckHealth(ctx context.Context, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.Default()
	}
	port := probePort(logger)
	url := fmt.Sprintf("http://127.0.0.1:%d/health", port)

	probeCtx, cancel := context.WithTimeout(ctx, healthcheckTimeout)
	defer cancel()

	request, err := http.NewRequestWithContext(probeCtx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("health probe %s failed: %w", url, err)
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(io.Discard, response.Body)

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("health probe %s answered %d", url, response.StatusCode)
	}
	logger.Info("health probe passed", "url", url)
	return nil
}

// probePort resolves the port the health probe targets.
//
//  1. The port the server published after binding. This is the only
//     authoritative answer: it is the port the running process holds.
//  2. When that file is absent (the server is not up yet, or an older build),
//     <PLATFORM_ROOT>/.env is loaded and the file is consulted once more — the
//     dotenv file may itself move MCP_DATA_DIR — and then the requested port is
//     used.
//
// It deliberately does not re-run platform.SelectAvailablePort: in this process
// the server already holds the port, so a probe would pick a third, wrong one.
func probePort(logger *slog.Logger) int {
	if port, ok := bootstrap.ReadBoundPort(); ok {
		logger.Debug("probing the port the server published", "port", port, "path", bootstrap.BoundPortPath())
		return port
	}
	// The server loads <PLATFORM_ROOT>/.env in bootstrap.Load; this subcommand
	// does not run Load, so without this a PORT that only the dotenv file
	// declares would never reach RequestedPort(). A malformed file must not stop
	// the probe: it falls through to the requested port.
	if err := bootstrap.LoadPlatformEnv(); err != nil {
		logger.Warn("could not load the platform .env; falling back to the requested port", "error", err)
	}
	if port, ok := bootstrap.ReadBoundPort(); ok {
		logger.Debug("probing the port the server published", "port", port, "path", bootstrap.BoundPortPath())
		return port
	}
	port := bootstrap.RequestedPort()
	logger.Debug("no published bound port; probing the requested port", "port", port)
	return port
}
