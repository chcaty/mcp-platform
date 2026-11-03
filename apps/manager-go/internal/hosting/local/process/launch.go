package process

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// resolveStart resolves the declared start command into a concrete executable
// and argument list, preparing a Python virtual environment or Node
// dependencies when the source declares them.
func (p *Supervisor) resolveStart(ctx context.Context, spec Spec, directory, runtimeDirectory string, port int) (string, []string, map[string]string, error) {
	values := replaceRuntimeValues(spec.Command, directory, port)
	requested := strings.ToLower(values[0])
	hasPythonProject := fileExists(filepath.Join(directory, "pyproject.toml"))
	hasRequirements := fileExists(filepath.Join(directory, "requirements.txt"))
	declaresPython := requested == "python" || requested == "python3" || requested == "py" || strings.HasSuffix(requested, ".py")

	runtimeKind := "command"
	switch {
	case hasPythonProject || hasRequirements || declaresPython:
		runtimeKind = "python"
	case fileExists(filepath.Join(directory, "package.json")):
		runtimeKind = "node"
	}

	switch runtimeKind {
	case "python":
		return p.resolvePythonStart(ctx, values, directory, runtimeDirectory, hasPythonProject)
	case "node":
		if err := p.prepareNodeDependencies(ctx, directory, runtimeDirectory, dependencyFingerprint(runtimeKind, directory)); err != nil {
			return "", nil, nil, err
		}
	}
	return values[0], values[1:], nil, nil
}

// resolvePythonStart prepares and resolves the Python runtime, mirroring the TS
// resolveStart: uv when a pyproject.toml is present and uv works, otherwise a
// per-service virtual environment whose dependencies are re-installed only when
// the dependency fingerprint changed.
func (p *Supervisor) resolvePythonStart(ctx context.Context, values []string, directory, runtimeDirectory string, hasPythonProject bool) (string, []string, map[string]string, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, nil, err
	}
	if hasPythonProject && commandWorks(ctx, "uv", "--version") {
		args := append([]string{"run", "--project", directory}, values...)
		return "uv", args, map[string]string{
			"UV_PROJECT_ENVIRONMENT": filepath.Join(runtimeDirectory, ".venv"),
		}, nil
	}
	python, err := findPython(ctx)
	if err != nil {
		return "", nil, nil, err
	}
	virtualEnvironment, err := filepath.Abs(filepath.Join(runtimeDirectory, ".venv"))
	if err != nil {
		return "", nil, nil, fmt.Errorf("resolving Python virtual environment: %w", err)
	}
	executable := filepath.Join(virtualEnvironment, "bin", "python")
	stampPath := filepath.Join(runtimeDirectory, "dependency.sha256")
	repaired, err := preparePythonEnvironment(ctx, python, virtualEnvironment, directory)
	if err != nil {
		return "", nil, nil, err
	}
	fingerprint := dependencyFingerprint("python", directory)
	if repaired || readFileStringOrEmpty(stampPath) != fingerprint {
		if err := os.Remove(stampPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", nil, nil, fmt.Errorf("invalidating Python dependency stamp for %s: %w", directory, err)
		}
		switch {
		case hasPythonProject:
			if err := runCommand(ctx, executable, []string{"-I", "-m", "pip", "install", "--disable-pip-version-check", "-e", directory}, directory); err != nil {
				return "", nil, nil, err
			}
		case fileExists(filepath.Join(directory, "requirements.txt")):
			if err := runCommand(ctx, executable, []string{"-I", "-m", "pip", "install", "--disable-pip-version-check", "-r", filepath.Join(directory, "requirements.txt")}, directory); err != nil {
				return "", nil, nil, err
			}
		}
		if err := ctx.Err(); err != nil {
			return "", nil, nil, err
		}
		if err := os.WriteFile(stampPath, []byte(fingerprint), 0o644); err != nil {
			return "", nil, nil, fmt.Errorf("writing dependency stamp for %s: %w", directory, err)
		}
	}

	declaredCommand := values[0]
	declaredArgs := values[1:]
	binaryDirectory := filepath.Join(virtualEnvironment, "bin")
	env := map[string]string{
		"PATH":        binaryDirectory + string(os.PathListSeparator) + os.Getenv("PATH"),
		"VIRTUAL_ENV": virtualEnvironment,
	}
	switch {
	case declaredCommand == "python" || declaredCommand == "python3" || declaredCommand == "py":
		args := declaredArgs
		if declaredCommand == "py" && len(args) > 0 && args[0] == "-3" {
			args = args[1:]
		}
		return executable, args, env, nil
	case strings.HasSuffix(declaredCommand, ".py"):
		return executable, append([]string{declaredCommand}, declaredArgs...), env, nil
	}
	installed := filepath.Join(binaryDirectory, declaredCommand)
	if !fileExists(installed) {
		return "", nil, nil, fmt.Errorf("python project did not provide the declared command or script: %s", declaredCommand)
	}
	return installed, declaredArgs, env, nil
}

// prepareNodeDependencies installs Node dependencies when the fingerprint
// changed since the last install.
func (p *Supervisor) prepareNodeDependencies(ctx context.Context, directory, runtimeDirectory, fingerprint string) error {
	stampPath := filepath.Join(runtimeDirectory, "dependency.sha256")
	if readFileStringOrEmpty(stampPath) == fingerprint {
		return nil
	}
	args := []string{"install"}
	if fileExists(filepath.Join(directory, "package-lock.json")) {
		args = []string{"ci"}
	}
	if err := runCommand(ctx, "npm", args, directory); err != nil {
		return err
	}
	if err := os.WriteFile(stampPath, []byte(fingerprint), 0o644); err != nil {
		return fmt.Errorf("writing dependency stamp for %s: %w", directory, err)
	}
	return nil
}

// dependencyFingerprint hashes the dependency manifests of a source directory.
func dependencyFingerprint(runtimeKind, directory string) string {
	hash := sha256.New()
	_, _ = io.WriteString(hash, runtimeKind)
	_, _ = hash.Write([]byte{0})
	_, _ = io.WriteString(hash, directory)
	_, _ = hash.Write([]byte{0})
	for _, name := range []string{"pyproject.toml", "uv.lock", "requirements.txt", "package.json", "package-lock.json"} {
		if data, err := os.ReadFile(filepath.Join(directory, name)); err == nil {
			_, _ = hash.Write(data)
		}
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// findPython returns the first working Python 3 launcher.
func findPython(ctx context.Context) (string, error) {
	for _, candidate := range []string{"python3", "python"} {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if commandWorks(ctx, candidate, "--version") {
			return candidate, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return "", errors.New("python 3 or uv is required to run this MCP source")
}

// commandWorks reports whether a command can be executed successfully.
func commandWorks(ctx context.Context, command string, args ...string) bool {
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, command, args...)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run() == nil
}

// runCommand runs a dependency-preparation command, streaming its output to the
// Manager's own stdio.
func runCommand(ctx context.Context, command string, args []string, directory string) error {
	slog.Info("[local-process] preparing", "command", command, "args", args, "directory", directory)
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Dir = directory
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s exited with %w", command, err)
	}
	return nil
}

// fileExists reports whether path is an existing regular file.
func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// readFileStringOrEmpty reads a file, treating a read failure as empty.
func readFileStringOrEmpty(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}
