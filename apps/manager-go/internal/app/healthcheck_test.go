package app

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mcp-platform/manager/internal/bootstrap"
)

// newHealthServer starts a server answering status on /health and returns it
// together with the port it listens on.
func newHealthServer(t *testing.T, status int) (*httptest.Server, int) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(status)
	}))
	t.Cleanup(server.Close)
	port, ok := server.Listener.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("listener address %T is not TCP", server.Listener.Addr())
	}
	return server, port.Port
}

// publishBoundPort writes the port the "server" bound, the way app.Run does once
// the listener exists.
func publishBoundPort(t *testing.T, port int) {
	t.Helper()
	dataDir := t.TempDir()
	t.Setenv("MCP_DATA_DIR", dataDir)
	if err := os.WriteFile(filepath.Join(dataDir, bootstrap.BoundPortFileName), []byte(strconv.Itoa(port)+"\n"), 0o644); err != nil {
		t.Fatalf("write bound-port file: %v", err)
	}
}

// TestCheckHealthProbesThePublishedBoundPort is the defect: the probe used to
// target bootstrap.RequestedPort(), but the server can bind a different port
// (platform.SelectAvailablePort) and the healthcheck process never loaded
// <PLATFORM_ROOT>/.env. The port the server published must win over the
// requested one.
func TestCheckHealthProbesThePublishedBoundPort(t *testing.T) {
	_, port := newHealthServer(t, http.StatusOK)
	publishBoundPort(t, port)
	// A requested port that cannot possibly be the listener: if the probe used
	// it, CheckHealth would fail to connect.
	t.Setenv("PORT", "1")
	t.Setenv("MANAGER_PORT", "1")

	if err := CheckHealth(context.Background(), slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("CheckHealth() error = %v, want the published bound port to be probed", err)
	}
}

// TestCheckHealthHonoursThePublishedPortAndThe2xxRule pins that the published
// port is really the target: a listener that answers 503 on it fails the probe
// (the exit-code contract), and the error names that port.
func TestCheckHealthHonoursThePublishedPortAndThe2xxRule(t *testing.T) {
	_, port := newHealthServer(t, http.StatusServiceUnavailable)
	publishBoundPort(t, port)
	// A second, healthy server on another port must not be probed instead.
	_, healthy := newHealthServer(t, http.StatusOK)
	t.Setenv("PORT", strconv.Itoa(healthy))
	t.Setenv("MANAGER_PORT", strconv.Itoa(healthy))

	err := CheckHealth(context.Background(), slog.New(slog.DiscardHandler))
	if err == nil {
		t.Fatal("CheckHealth() = nil, want a non-2xx answer to fail the probe")
	}
	if !strings.Contains(err.Error(), ":"+strconv.Itoa(port)) {
		t.Fatalf("CheckHealth() error = %q, want it to name the published port %d", err, port)
	}
}

// TestCheckHealthFallsBackToDotEnvThenRequestedPort covers the absent-file path:
// the probe loads <PLATFORM_ROOT>/.env (which the server does in Load and the
// healthcheck process otherwise never did) and then probes the requested port.
func TestCheckHealthFallsBackToDotEnvThenRequestedPort(t *testing.T) {
	_, port := newHealthServer(t, http.StatusOK)

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("PORT="+strconv.Itoa(port)+"\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	t.Setenv("PLATFORM_ROOT", root)
	// A data directory with no published port, so the file lookup misses and the
	// requested-port fallback is exercised.
	t.Setenv("MCP_DATA_DIR", t.TempDir())
	unsetEnv(t, "PORT")
	unsetEnv(t, "MANAGER_PORT")

	if err := CheckHealth(context.Background(), slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("CheckHealth() error = %v, want the .env PORT to be probed", err)
	}
}

// TestCheckHealthFallsBackToTheRequestedPortWhenNothingWasPublished covers the
// older-build case with no dotenv file: the probe still honours --port/PORT and
// reports the connection failure (non-zero exit) rather than probing a
// re-selected port.
func TestCheckHealthFallsBackToTheRequestedPortWhenNothingWasPublished(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PLATFORM_ROOT", root)
	t.Setenv("MCP_DATA_DIR", filepath.Join(root, "state"))
	closed := freePort(t)
	t.Setenv("PORT", strconv.Itoa(closed))
	unsetEnv(t, "MANAGER_PORT")

	err := CheckHealth(context.Background(), slog.New(slog.DiscardHandler))
	if err == nil {
		t.Fatal("CheckHealth() = nil, want the probe against a closed port to fail")
	}
	if !strings.Contains(err.Error(), ":"+strconv.Itoa(closed)) {
		t.Fatalf("CheckHealth() error = %q, want it to name the requested port %d", err, closed)
	}
}

// freePort returns a port nothing is listening on.
func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve a port: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatalf("release the port: %v", err)
	}
	return port
}

// unsetEnv removes a variable for the duration of one test and restores it
// afterwards: RequestedPort only reads the dotenv value for a genuinely unset
// variable (an existing one wins), and t.Setenv cannot express "absent".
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
