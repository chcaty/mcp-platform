package bootstrap

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mcp-platform/manager/internal/platform"
	mobyclient "github.com/moby/moby/client"
)

// probeTimeout bounds a single dependency probe so a hung binary cannot stall
// startup validation.
const probeTimeout = 5 * time.Second

// maxVersionLength bounds the reported version text.
const maxVersionLength = 200

// Dependency is one external tool or service the platform needs.
type Dependency struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
	Found    bool   `json:"found"`
	Version  string `json:"version,omitempty"`
	Path     string `json:"path,omitempty"`
	Error    string `json:"error,omitempty"`
}

// ValidationReport is the outcome of a startup dependency check.
type ValidationReport struct {
	OK           bool         `json:"ok"`
	Dependencies []Dependency `json:"dependencies"`
}

// ValidateDependencies probes the tools the selected hosting mode needs:
// the Docker Engine through its API, python3/node where relevant, and the
// database.
//
// Git is no longer probed as an executable. Catalog synchronization is go-git in
// process and SSH keys go through golang.org/x/crypto/ssh, so there is no binary
// to be missing; the capability is still reported so the Settings page lists one
// line per platform capability. Local hosting still probes python3 and node
// because it runs MCP sources on this host.
//
// kubectl is likewise absent. The Kubernetes driver talks to the API through
// client-go, and Gateway node discovery does too, so nothing in the Manager
// spawns kubectl any more and the image no longer ships it.
//
// Nothing here fails the process: a missing dependency is reported, not fatal.
func ValidateDependencies(ctx context.Context, config *Config, hosting platform.HostingModeInfo) ValidationReport {
	if config == nil {
		config = &Config{}
	}

	localHosting := hosting.Capabilities.LocalSupervisor
	gitHosting := hosting.Mode == platform.HostingGit
	dockerRequired := gitHosting && config.RuntimeProvider != "kubernetes"

	dependencies := make([]Dependency, 0, 8)
	dependencies = append(dependencies,
		probeDocker(ctx, dockerRequired),
		gitDependency(gitHosting),
	)

	if localHosting {
		// Local source discovery launches MCP processes, so the interpreters are
		// relevant; neither is required because a source may need only one.
		dependencies = append(dependencies,
			probeExecutable(ctx, "python3", false, "--version"),
			probeExecutable(ctx, "node", false, "--version"),
		)
	}

	dependencies = append(dependencies, probeDatabase(ctx, config))

	if localHosting {
		dependencies = append(dependencies,
			probeWritableDirectory("MCP_SOURCES_DIR", config.McpSourcesDir),
			probeWritableDirectory("MCP_DATA_DIR", config.DataDir),
		)
	}

	report := ValidationReport{Dependencies: dependencies}
	missing := make([]string, 0, len(dependencies))
	for _, dependency := range dependencies {
		if !dependency.Required {
			continue
		}
		if dependency.Found && dependency.Error == "" {
			continue
		}
		report.OK = false
		missing = append(missing, dependency.Name)
	}
	report.OK = len(missing) == 0

	if report.OK {
		slog.Info("[startup] dependency check passed", "mode", hosting.Mode,
			"provider", config.RuntimeProvider, "dependencies", len(dependencies))
	} else {
		slog.Warn("[startup] required dependencies are unavailable",
			"mode", hosting.Mode, "provider", config.RuntimeProvider, "missing", strings.Join(missing, ", "))
	}
	return report
}

// probeDocker reports whether the Docker Engine is reachable.
//
// It replaces `docker --version`, which only proved a binary was on PATH: a
// Manager running without the socket mounted reported a healthy dependency and
// then failed every single deploy. The Manager talks to the Engine over its HTTP
// API now, so the probe asks the question that actually matters — can this
// process reach the daemon — and reports the daemon's own version.
func probeDocker(ctx context.Context, required bool) Dependency {
	dependency := Dependency{Name: "docker", Required: required}

	client, err := mobyclient.New(mobyclient.FromEnv)
	if err != nil {
		dependency.Error = err.Error()
		return dependency
	}
	defer func() { _ = client.Close() }()
	dependency.Path = client.DaemonHost()

	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	version, err := client.ServerVersion(probeCtx, mobyclient.ServerVersionOptions{})
	if err != nil {
		dependency.Error = fmt.Sprintf("Docker Engine at %s is unreachable: %v", client.DaemonHost(), err)
		return dependency
	}
	dependency.Found = true
	dependency.Version = fmt.Sprintf("Docker Engine %s (API %s, %s/%s)",
		version.Version, version.APIVersion, version.Os, version.Arch)
	return dependency
}

// gitDependency reports the Git capability.
//
// There is no executable to look for any more: catalog synchronization is
// go-git, in process, and SSH deploy keys are parsed by golang.org/x/crypto/ssh.
// The entry stays so an operator still sees one line per capability, and so a
// report produced by an older deployment remains comparable.
func gitDependency(required bool) Dependency {
	return Dependency{
		Name:     "git",
		Required: required,
		Found:    true,
		Version:  "go-git (in process; no git binary required)",
	}
}

// probeExecutable looks a tool up on PATH and runs a cheap version command. The
// binary is reported as found once it is on PATH; a failing version command is
// recorded as an error so a broken installation is not mistaken for a healthy
// one.
//
// It is used for the local-process interpreters (python3, node) only: the
// platform's own dependencies are SDK clients, not binaries.
func probeExecutable(ctx context.Context, name string, required bool, args ...string) Dependency {
	dependency := Dependency{Name: name, Required: required}

	path, err := exec.LookPath(name)
	if err != nil {
		dependency.Error = fmt.Sprintf("%s is not on PATH", name)
		return dependency
	}
	dependency.Found = true
	dependency.Path = path

	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	command := exec.CommandContext(probeCtx, path, args...)
	var output bytes.Buffer
	command.Stdout = &output
	command.Stderr = &output
	if err := command.Run(); err != nil {
		dependency.Error = fmt.Sprintf("%s %s failed: %v", name, strings.Join(args, " "), err)
		return dependency
	}
	dependency.Version = firstLine(output.String())
	return dependency
}

// probeDatabase pings the configured PostgreSQL instance. An unset DATABASE_URL
// is not an error: the Manager degrades to in-memory state.
func probeDatabase(ctx context.Context, config *Config) Dependency {
	dependency := Dependency{Name: "database"}
	if strings.TrimSpace(config.DatabaseURL) == "" {
		dependency.Error = "DATABASE_URL is not set; running without persistent storage"
		return dependency
	}
	dependency.Required = true

	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	connection, err := pgx.Connect(probeCtx, config.DatabaseURL)
	if err != nil {
		dependency.Error = err.Error()
		return dependency
	}
	defer func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), probeTimeout)
		defer closeCancel()
		_ = connection.Close(closeCtx)
	}()

	if err := connection.Ping(probeCtx); err != nil {
		dependency.Error = err.Error()
		return dependency
	}
	dependency.Found = true

	var version string
	if err := connection.QueryRow(probeCtx, "show server_version").Scan(&version); err == nil {
		dependency.Version = "PostgreSQL " + strings.TrimSpace(version)
	}
	return dependency
}

// probeWritableDirectory creates a directory and proves it accepts a write.
// Presence alone is not enough: a read-only mount passes a stat check but breaks
// local hosting at the first deployment.
func probeWritableDirectory(name, directory string) Dependency {
	dependency := Dependency{Name: name, Required: true, Path: directory}
	if strings.TrimSpace(directory) == "" {
		dependency.Error = "no directory configured"
		return dependency
	}
	if err := os.MkdirAll(directory, 0o755); err != nil {
		dependency.Error = err.Error()
		return dependency
	}
	probe, err := os.CreateTemp(directory, ".mcp-platform-write-check-*")
	if err != nil {
		dependency.Error = err.Error()
		return dependency
	}
	probeName := probe.Name()
	_ = probe.Close()
	_ = os.Remove(probeName)
	dependency.Found = true
	return dependency
}

// firstLine returns the first non-empty line of a probe's output, bounded so a
// chatty tool cannot flood the report.
func firstLine(output string) string {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if len(line) > maxVersionLength {
			return line[:maxVersionLength]
		}
		return line
	}
	return ""
}
