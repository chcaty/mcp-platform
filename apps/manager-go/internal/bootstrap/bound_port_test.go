package bootstrap

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestPublishBoundPortRoundTrips pins the writer/reader contract of the file the
// healthcheck subcommand reads: the running Manager writes the port it bound to
// <MCP_DATA_DIR>/manager-bound-port, and the probe process reads it back.
func TestPublishBoundPortRoundTrips(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("MCP_DATA_DIR", dataDir)

	PublishBoundPort(dataDir, 4711, nil)

	if got, want := BoundPortPath(), filepath.Join(dataDir, BoundPortFileName); got != want {
		t.Fatalf("BoundPortPath() = %q, want %q", got, want)
	}
	data, err := os.ReadFile(BoundPortPath())
	if err != nil {
		t.Fatalf("the bound-port file was not written: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != "4711" {
		t.Fatalf("bound-port file = %q, want the decimal port", got)
	}
	port, ok := ReadBoundPort()
	if !ok || port != 4711 {
		t.Fatalf("ReadBoundPort() = (%d, %v), want (4711, true)", port, ok)
	}
}

// TestBoundPortPathFollowsTheDataDirectory pins that the file lives where the
// server's state does: MCP_DATA_DIR when set, <PLATFORM_ROOT>/data otherwise.
func TestBoundPortPathFollowsTheDataDirectory(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PLATFORM_ROOT", root)

	t.Setenv("MCP_DATA_DIR", filepath.Join(root, "state"))
	if got, want := BoundPortPath(), filepath.Join(root, "state", BoundPortFileName); got != want {
		t.Fatalf("BoundPortPath() with MCP_DATA_DIR = %q, want %q", got, want)
	}

	// An unset MCP_DATA_DIR must resolve the same default Load() uses.
	if err := os.Unsetenv("MCP_DATA_DIR"); err != nil {
		t.Fatalf("unset MCP_DATA_DIR: %v", err)
	}
	if got, want := BoundPortPath(), filepath.Join(root, "data", BoundPortFileName); got != want {
		t.Fatalf("BoundPortPath() without MCP_DATA_DIR = %q, want %q", got, want)
	}
}

// TestReadBoundPortRejectsAnAbsentOrUnusableFile covers the fallback trigger: a
// missing file (the server is not up yet, or an older build) and a file that does
// not hold a port must both report "no published port" rather than a bogus one.
func TestReadBoundPortRejectsAnAbsentOrUnusableFile(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("MCP_DATA_DIR", dataDir)

	if port, ok := ReadBoundPort(); ok {
		t.Fatalf("ReadBoundPort() with no file = (%d, true), want ok=false", port)
	}

	for _, content := range []string{"", "not-a-port\n", "0\n", "-1\n", "70000\n"} {
		if err := os.WriteFile(BoundPortPath(), []byte(content), 0o644); err != nil {
			t.Fatalf("write fixture %q: %v", content, err)
		}
		if port, ok := ReadBoundPort(); ok {
			t.Fatalf("ReadBoundPort() with %q = (%d, true), want ok=false", content, port)
		}
	}
}

// TestPublishBoundPortFailureIsBestEffort pins that publishing can never stop the
// Manager: a state directory that cannot be created or written is logged and
// swallowed, and the probe then falls back to the requested port.
func TestPublishBoundPortFailureIsBestEffort(t *testing.T) {
	t.Setenv("MCP_DATA_DIR", t.TempDir())
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory\n"), 0o644); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	// A path *under a regular file* can never be created, whatever the test runs
	// as: MkdirAll fails with ENOTDIR even for root.
	unwritable := filepath.Join(blocker, "state")

	PublishBoundPort(unwritable, 4711, nil)

	if _, err := os.Stat(filepath.Join(unwritable, BoundPortFileName)); err == nil {
		t.Fatal("PublishBoundPort wrote into a path that cannot exist")
	}
	// An invalid port is also a no-op rather than a file holding junk.
	PublishBoundPort(t.TempDir(), 0, nil)
	if _, ok := ReadBoundPort(); ok {
		t.Fatal("an invalid port was published")
	}
}

// TestLoadPlatformEnvMakesADotEnvPortVisible is the fallback the probe relies on:
// the healthcheck process never runs Load(), so it loads <PLATFORM_ROOT>/.env
// itself before falling back to RequestedPort().
func TestLoadPlatformEnvMakesADotEnvPortVisible(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PLATFORM_ROOT", root)
	// RequestedPort() must not already see a port, or the dotenv value is skipped
	// (an existing variable wins) and the test proves nothing.
	unsetEnv(t, "PORT")
	unsetEnv(t, "MANAGER_PORT")

	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("PORT=4712\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	if got := RequestedPort(); got == 4712 {
		t.Fatal("the dotenv file leaked into the environment before LoadPlatformEnv")
	}
	if err := LoadPlatformEnv(); err != nil {
		t.Fatalf("LoadPlatformEnv() error = %v", err)
	}
	if got := RequestedPort(); got != 4712 {
		t.Fatalf("RequestedPort() after LoadPlatformEnv = %d, want 4712", got)
	}

	// A missing .env is not an error.
	if err := os.Remove(filepath.Join(root, ".env")); err != nil {
		t.Fatalf("remove .env: %v", err)
	}
	if err := LoadPlatformEnv(); err != nil {
		t.Fatalf("LoadPlatformEnv() without a file error = %v", err)
	}
}

// unsetEnv removes a variable for the duration of one test and restores it
// afterwards. t.Setenv cannot express "absent", and RequestedPort only consults
// the dotenv value when the variable is genuinely unset.
func unsetEnv(t *testing.T, key string) {
	t.Helper()
	previous, present := os.LookupEnv(key)
	if err := os.Unsetenv(key); err != nil {
		t.Fatalf("unset %s: %v", key, err)
	}
	t.Cleanup(func() {
		if present {
			_ = os.Setenv(key, previous)
			return
		}
		_ = os.Unsetenv(key)
	})
}

// TestPublishBoundPortUsesThePortArgument documents the authoritative part of the
// contract: the file carries the port the caller passes, which is the port the
// listener was created on — never a re-resolution of the request.
func TestPublishBoundPortUsesThePortArgument(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("MCP_DATA_DIR", dataDir)
	t.Setenv("PORT", "9999")

	PublishBoundPort(dataDir, 8081, nil)

	data, err := os.ReadFile(BoundPortPath())
	if err != nil {
		t.Fatalf("read bound-port file: %v", err)
	}
	if got, want := strings.TrimSpace(string(data)), strconv.Itoa(8081); got != want {
		t.Fatalf("published port = %q, want the bound port %q (not the requested PORT)", got, want)
	}
}
