package process

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"time"
)

// preparePythonEnvironment verifies both the interpreter's isolation and pip.
// A Python executable can survive a failed venv creation, and uv environments
// normally omit pip. Neither case makes an existing dependency stamp reliable.
func preparePythonEnvironment(ctx context.Context, python, virtualEnvironment, directory string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	executable := filepath.Join(virtualEnvironment, "bin", "python")
	created := !fileExists(executable)
	if created {
		if err := runCommand(ctx, python, []string{"-m", "venv", virtualEnvironment}, directory); err != nil {
			return false, fmt.Errorf("creating Python virtual environment %s; verify venv/ensurepip support is installed: %w", virtualEnvironment, err)
		}
	}
	// The check must precede any installer: a stray system-Python symlink without
	// pyvenv.cfg must not turn a local dependency install into a global one.
	const isolated = "import os, sys; sys.exit(0 if sys.prefix != sys.base_prefix and os.path.realpath(sys.prefix) == os.path.realpath(sys.argv[1]) else 1)"
	if !commandWorks(ctx, executable, "-I", "-c", isolated, virtualEnvironment) {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		return false, fmt.Errorf("Python executable %s is not usable in its expected virtual environment; repair this service's environment with python -m venv", executable)
	}
	available, err := pythonPipAvailable(ctx, executable)
	if err != nil {
		return false, err
	}
	if available {
		return created, nil
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := runCommand(ctx, executable, []string{"-I", "-m", "ensurepip", "--upgrade"}, directory); err != nil {
		if contextErr := ctx.Err(); contextErr != nil {
			return false, contextErr
		}
		return false, fmt.Errorf("preparing pip in virtual environment %s; verify this interpreter's venv/ensurepip support is installed: %w", virtualEnvironment, err)
	}
	available, err = pythonPipAvailable(ctx, executable)
	if err != nil {
		return false, err
	}
	if !available {
		return false, fmt.Errorf("pip is still unavailable in virtual environment %s after ensurepip; repair this service's Python environment", virtualEnvironment)
	}
	return true, nil
}

// Probe only module availability: pip's CLI imports many files and can be slow
// on mounted source trees. An unsuccessful probe is not evidence of missing pip.
func pythonPipAvailable(ctx context.Context, executable string) (bool, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	const probe = "import importlib.util, sys; sys.exit(0 if importlib.util.find_spec('pip') is not None else 3)"
	cmd := exec.CommandContext(probeCtx, executable, "-I", "-c", probe)
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	err := cmd.Run()
	if probeCtx.Err() != nil {
		return false, fmt.Errorf("checking pip availability in %s: %w", executable, probeCtx.Err())
	}
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 3 {
		return false, nil
	}
	return false, fmt.Errorf("checking pip availability in %s: %w", executable, err)
}
