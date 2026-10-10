package bootstrap

import (
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mcp-platform/contracts/envfile"
)

// BoundPortFileName is the file the running Manager publishes the port it bound
// to, inside the state/data directory (MCP_DATA_DIR, default <PLATFORM_ROOT>/data).
//
// It holds the decimal port and a trailing newline. The name is deliberately
// not derived from the configuration: the `healthcheck` subcommand runs in a
// *separate* process (distroless has no shell and no curl, so the container
// probe is `/manager healthcheck`), and the only way that process can learn the
// port the server actually bound is for the server to write it down.
const BoundPortFileName = "manager-bound-port"

// BoundPortPath is where the running Manager publishes its bound port.
//
// The directory is resolved exactly as Load() resolves config.DataDir —
// MCP_DATA_DIR, then <PLATFORM_ROOT>/data — so the writer and the reader of the
// file agree even when the healthcheck process did not load <PLATFORM_ROOT>/.env
// itself.
func BoundPortPath() string {
	return filepath.Join(resolveDataDir(resolveRoot()), BoundPortFileName)
}

// PublishBoundPort records the port the listener was bound to so the healthcheck
// process can probe it.
//
// It is best-effort by contract: a state directory that cannot be written must
// never stop the Manager from serving, so a failure is logged and swallowed.
// Callers must only call it after the listener exists; the value they pass is
// then the port the process actually holds, not a re-resolution of what the
// operator asked for.
func PublishBoundPort(dataDir string, port int, logger *slog.Logger) {
	if logger == nil {
		logger = slog.Default()
	}
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" || port <= 0 || port > 65535 {
		return
	}
	path := filepath.Join(dataDir, BoundPortFileName)
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		logger.Warn("could not create the state directory for the bound-port file; the health probe will fall back to the requested port",
			"path", path, "error", err)
		return
	}
	if err := os.WriteFile(path, []byte(strconv.Itoa(port)+"\n"), 0o644); err != nil {
		logger.Warn("could not publish the bound port; the health probe will fall back to the requested port",
			"path", path, "port", port, "error", err)
		return
	}
	logger.Info("published the bound port for the health probe", "path", path, "port", port)
}

// ReadBoundPort returns the port the running Manager published, and whether the
// file held a usable one.
//
// A missing file is the normal "the server is not up yet, or this is an older
// build" case, not an error.
func ReadBoundPort() (int, bool) {
	return readBoundPortFile(BoundPortPath())
}

// readBoundPortFile parses a published bound-port file.
func readBoundPortFile(path string) (int, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	port, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || port <= 0 || port > 65535 {
		return 0, false
	}
	return port, true
}

// LoadPlatformEnv loads <PLATFORM_ROOT>/.env into the process environment, the
// way Load() does before it reads any configuration.
//
// The `healthcheck` subcommand never runs Load(), so without this a PORT that
// only the dotenv file declares would fall back to the 8080 default in the
// probe. An existing environment variable still wins, and a missing file is not
// an error (see envfile.LoadEnvFile).
func LoadPlatformEnv() error {
	return envfile.LoadEnvFile(filepath.Join(resolveRoot(), ".env"))
}
