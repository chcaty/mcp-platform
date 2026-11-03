package process

import (
	"archive/zip"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func pythonForTest(t *testing.T) string {
	t.Helper()
	python, err := findPython(t.Context())
	if err != nil || !commandWorks(t.Context(), python, "-c", "import venv, ensurepip") {
		t.Skip("Python venv and ensurepip are required for this offline regression")
	}
	return python
}

func writePythonWheel(t *testing.T, directory string) string {
	t.Helper()
	path := filepath.Join(directory, "local_probe-1.0.0-py3-none-any.whl")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	for name, content := range map[string]string{
		"local_probe/__init__.py":              "VALUE = 'ready'\n",
		"local_probe-1.0.0.dist-info/METADATA": "Metadata-Version: 2.1\nName: local-probe\nVersion: 1.0.0\n",
		"local_probe-1.0.0.dist-info/WHEEL":    "Wheel-Version: 1.0\nGenerator: mcp-test\nRoot-Is-Purelib: true\nTag: py3-none-any\n",
		"local_probe-1.0.0.dist-info/RECORD":   "",
	} {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestResolvePythonStartRepairsEnvironmentWithoutPip(t *testing.T) {
	python := pythonForTest(t)
	t.Setenv("PIP_NO_INDEX", "1")
	t.Setenv("PIP_DISABLE_PIP_VERSION_CHECK", "1")
	for _, test := range []struct {
		name         string
		stamped      bool
		missingWheel bool
	}{
		{name: "partial creation"},
		{name: "previous dependency stamp", stamped: true},
		{name: "failed installation after repair", stamped: true, missingWheel: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory, runtimeDirectory := t.TempDir(), t.TempDir()
			wheel := writePythonWheel(t, directory)
			if err := os.WriteFile(filepath.Join(directory, "requirements.txt"), []byte(wheel+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			venv := filepath.Join(runtimeDirectory, ".venv")
			if output, err := exec.CommandContext(t.Context(), python, "-m", "venv", "--without-pip", venv).CombinedOutput(); err != nil {
				t.Fatalf("create pip-less environment: %v: %s", err, output)
			}
			if commandWorks(t.Context(), filepath.Join(venv, "bin", "python"), "-m", "pip", "--version") {
				t.Fatal("fixture unexpectedly contains pip")
			}
			if test.stamped {
				if err := os.WriteFile(filepath.Join(runtimeDirectory, "dependency.sha256"), []byte(dependencyFingerprint("python", directory)), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if test.missingWheel {
				wheelData, err := os.ReadFile(wheel)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(wheel); err != nil {
					t.Fatal(err)
				}
				if _, _, _, err := (&Supervisor{}).resolvePythonStart(t.Context(), []string{"python", "server.py"}, directory, runtimeDirectory, false); err == nil {
					t.Fatal("missing local wheel did not fail installation")
				}
				if fileExists(filepath.Join(runtimeDirectory, "dependency.sha256")) {
					t.Fatal("failed installation retained a success stamp")
				}
				if err := os.WriteFile(wheel, wheelData, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			executable, _, _, err := (&Supervisor{}).resolvePythonStart(t.Context(), []string{"python", "server.py"}, directory, runtimeDirectory, false)
			if err != nil {
				t.Fatal(err)
			}
			if !commandWorks(t.Context(), executable, "-I", "-c", "import pip, local_probe; assert local_probe.VALUE == 'ready'") {
				t.Fatal("repair did not install pip and the declared local dependency")
			}
			if got := readFileStringOrEmpty(filepath.Join(runtimeDirectory, "dependency.sha256")); got != dependencyFingerprint("python", directory) {
				t.Fatalf("successful dependency stamp = %q", got)
			}
		})
	}
}

func TestResolvePythonStartDoesNotStampFailedPipRepair(t *testing.T) {
	pythonForTest(t)
	directory, runtimeDirectory := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "requirements.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(runtimeDirectory, ".venv", "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	// A command fixture isolates a failed standard-library bootstrap. It never
	// invokes pip, touches the system interpreter, or contacts a package index.
	script := "#!/bin/sh\ncase \"$*\" in\n  *find_spec*) exit 3 ;;\n  '-I -c '*) exit 0 ;;\n  *ensurepip*) exit 17 ;;\n  *) exit 1 ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "python"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	_, _, _, err := (&Supervisor{}).resolvePythonStart(t.Context(), []string{"python"}, directory, runtimeDirectory, false)
	if err == nil || !strings.Contains(err.Error(), "ensurepip") {
		t.Fatalf("bootstrap error = %v", err)
	}
	if fileExists(filepath.Join(runtimeDirectory, "dependency.sha256")) {
		t.Fatal("failed bootstrap wrote a dependency stamp")
	}
}

func TestResolvePythonStartRejectsNonVirtualInterpreter(t *testing.T) {
	python := pythonForTest(t)
	resolved, err := exec.LookPath(python)
	if err != nil {
		t.Fatal(err)
	}
	directory, runtimeDirectory := t.TempDir(), t.TempDir()
	bin := filepath.Join(runtimeDirectory, ".venv", "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(resolved, filepath.Join(bin, "python")); err != nil {
		t.Fatal(err)
	}
	_, _, _, err = (&Supervisor{}).resolvePythonStart(t.Context(), []string{"python"}, directory, runtimeDirectory, false)
	if err == nil || !strings.Contains(err.Error(), "virtual environment") {
		t.Fatalf("system interpreter was accepted for dependency installation: %v", err)
	}
	if fileExists(filepath.Join(runtimeDirectory, "dependency.sha256")) {
		t.Fatal("invalid environment wrote a dependency stamp")
	}
}

func TestResolvePythonStartPreservesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, _, err := (&Supervisor{}).resolvePythonStart(ctx, []string{"python"}, t.TempDir(), t.TempDir(), false)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled preparation = %v", err)
	}
}

func TestPythonPipAvailabilityPreservesProbeFailure(t *testing.T) {
	executable := filepath.Join(t.TempDir(), "python")
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nexit 17\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	available, err := pythonPipAvailable(t.Context(), executable)
	if available || err == nil || !strings.Contains(err.Error(), "exit status 17") {
		t.Fatalf("probe failure was classified as missing pip: %t, %v", available, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := pythonPipAvailable(ctx, executable); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled probe = %v", err)
	}
}
