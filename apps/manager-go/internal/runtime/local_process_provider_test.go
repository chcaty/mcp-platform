package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// localTestProvider builds a supervisor whose health gate always passes.
//
// The gate is stubbed rather than served: these tests are about the supervisor's
// own bookkeeping (which services are running, which spec each one holds, what
// happens when one fails), and a real HTTP server per case would only make them
// slower and flakier.
func localTestProvider(t *testing.T) *LocalProcessProvider {
	t.Helper()
	provider := NewLocalProcessProvider(LocalProcessOptions{Root: t.TempDir(), StartTimeout: 5 * time.Second})
	provider.probe = func(context.Context, string, time.Duration) bool { return true }
	t.Cleanup(func() { _ = provider.StopAll(context.Background()) })
	return provider
}

// sleeper is a command that stays alive until the supervisor stops it.
func sleeper() []string { return []string{"/bin/sh", "-c", "sleep 300"} }

// TestLocalEnvironmentPrecedence pins the merge order the Node supervisor uses:
// the host subset and inheritEnv first, then the env file, then the manifest
// environment, then the supervisor-owned PORT/MCP_PORT.
func TestLocalEnvironmentPrecedence(t *testing.T) {
	t.Setenv("MCP_TEST_INHERITED", "from-host")
	t.Setenv("MCP_TEST_OVERRIDDEN_BY_FILE", "from-host")
	t.Setenv("MCP_TEST_OVERRIDDEN_BY_MANIFEST", "from-host")

	directory := t.TempDir()
	envFile := filepath.Join(directory, ".env")
	if err := os.WriteFile(envFile, []byte(
		"MCP_TEST_FROM_FILE=file\n"+
			"MCP_TEST_FILE_PORT=${PORT}\n"+
			"MCP_TEST_FILE_ROOT=${PLUGIN_ROOT}/config\n"+
			"MCP_TEST_OVERRIDDEN_BY_FILE=file\n"+
			"MCP_TEST_OVERRIDDEN_BY_MANIFEST=file\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	provider := localTestProvider(t)
	environment := provider.environment(LocalProcessSpec{
		ServiceID: "svc",
		EnvFile:   envFile,
		InheritEnv: []string{
			"MCP_TEST_INHERITED",
			"MCP_TEST_OVERRIDDEN_BY_FILE",
			"MCP_TEST_OVERRIDDEN_BY_MANIFEST",
			// A duplicate and a blank name must both be tolerated.
			"MCP_TEST_INHERITED",
			"   ",
		},
		Env: map[string]string{
			"MCP_TEST_FROM_MANIFEST":          "manifest",
			"DATA_ENTRY_MCP_PORT":             "${PORT}",
			"EXCEL_EXPORT_CONFIG":             "${PLUGIN_ROOT}/config/server-config.json",
			"MCP_TEST_OVERRIDDEN_BY_MANIFEST": "manifest",
			// The supervisor owns the port, so a manifest value must not survive.
			"PORT": "1",
		},
	}, nil, directory, 4711)

	values := map[string]string{}
	for _, entry := range environment {
		key, value, _ := strings.Cut(entry, "=")
		values[key] = value
	}
	for key, expected := range map[string]string{
		"MCP_TEST_INHERITED":              "from-host",
		"MCP_TEST_OVERRIDDEN_BY_FILE":     "file",
		"MCP_TEST_OVERRIDDEN_BY_MANIFEST": "manifest",
		"MCP_TEST_FROM_FILE":              "file",
		"MCP_TEST_FILE_PORT":              "4711",
		"MCP_TEST_FILE_ROOT":              filepath.Join(directory, "config"),
		"MCP_TEST_FROM_MANIFEST":          "manifest",
		"DATA_ENTRY_MCP_PORT":             "4711",
		"EXCEL_EXPORT_CONFIG":             filepath.Join(directory, "config", "server-config.json"),
		"PORT":                            "4711",
		"MCP_PORT":                        "4711",
	} {
		if values[key] != expected {
			t.Errorf("%s = %q, want %q", key, values[key], expected)
		}
	}
	if _, ok := values["   "]; ok {
		t.Error("a blank inherited name must be ignored")
	}
}

// TestLocalReconcileStartsAndStopsTheDesiredSet pins the whole-set semantics:
// an omitted or disabled service is stopped, and every enabled one is running.
func TestLocalReconcileStartsAndStopsTheDesiredSet(t *testing.T) {
	provider := localTestProvider(t)
	ctx := context.Background()

	active, err := provider.Reconcile(ctx, []LocalProcessSource{
		{ServiceID: "alpha", Enabled: true, Spec: LocalProcessSpec{ServiceID: "alpha", Command: sleeper(), Directory: t.TempDir(), McpPath: "/mcp"}},
		{ServiceID: "beta", Enabled: true, Spec: LocalProcessSpec{ServiceID: "beta", Command: sleeper(), Directory: t.TempDir(), McpPath: "/mcp"}},
	})
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if len(active) != 2 {
		t.Fatalf("active = %+v, want both services", active)
	}
	for _, source := range active {
		if !strings.HasPrefix(source.URL, "http://127.0.0.1:") || !strings.HasSuffix(source.URL, "/mcp") {
			t.Errorf("%s url = %q, want the published loopback endpoint", source.ServiceID, source.URL)
		}
	}
	if got := len(provider.List()); got != 2 {
		t.Fatalf("running services = %d, want 2", got)
	}

	// Dropping a service and disabling another stops both, and the surviving one
	// keeps running.
	active, err = provider.Reconcile(ctx, []LocalProcessSource{
		{ServiceID: "beta", Enabled: true, Spec: LocalProcessSpec{ServiceID: "beta", Command: sleeper(), Directory: t.TempDir(), McpPath: "/mcp"}},
		{ServiceID: "gamma", Enabled: false, Spec: LocalProcessSpec{ServiceID: "gamma", Command: sleeper(), Directory: t.TempDir(), McpPath: "/mcp"}},
	})
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if len(active) != 1 || active[0].ServiceID != "beta" {
		t.Fatalf("active = %+v, want only beta", active)
	}
	running := map[string]bool{}
	for _, deployment := range provider.List() {
		running[deployment.ID] = true
	}
	if running["alpha"] {
		t.Error("an omitted service must be stopped")
	}
	if running["gamma"] {
		t.Error("a disabled service must not be started")
	}
}

func TestLocalReconcileReportsEachReadySource(t *testing.T) {
	provider := localTestProvider(t)
	betaReady := make(chan struct{})
	defer func() {
		select {
		case <-betaReady:
		default:
			close(betaReady)
		}
	}()
	provider.probe = func(_ context.Context, url string, _ time.Duration) bool {
		if strings.HasSuffix(url, "/beta-health") {
			select {
			case <-betaReady:
				return true
			default:
				return false
			}
		}
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	alphaDir, betaDir := t.TempDir(), t.TempDir()
	ready := make(chan string, 2)
	done := make(chan error, 1)
	go func() {
		_, err := provider.ReconcileWithProgress(ctx, []LocalProcessSource{
			{ServiceID: "alpha", Enabled: true, Spec: LocalProcessSpec{ServiceID: "alpha", Command: sleeper(), Directory: alphaDir, HealthPath: "/alpha-health"}},
			{ServiceID: "beta", Enabled: true, Spec: LocalProcessSpec{ServiceID: "beta", Command: sleeper(), Directory: betaDir, HealthPath: "/beta-health"}},
		}, func(source LocalProcessSource) { ready <- source.ServiceID })
		done <- err
	}()
	select {
	case id := <-ready:
		if id != "alpha" {
			t.Fatalf("first ready source = %s, want alpha", id)
		}
	case <-ctx.Done():
		t.Fatal("alpha was not reported ready")
	}
	select {
	case <-done:
		t.Fatal("reconcile finished before beta became healthy")
	default:
	}
	close(betaReady)
	select {
	case id := <-ready:
		if id != "beta" {
			t.Fatalf("second ready source = %s, want beta", id)
		}
	case <-ctx.Done():
		t.Fatal("beta was not reported ready")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// TestLocalReconcileIsolatesFailures pins the property the Node supervisor
// documents: one service failing must not affect the others.
func TestLocalReconcileIsolatesFailures(t *testing.T) {
	provider := localTestProvider(t)
	ctx := context.Background()

	active, err := provider.Reconcile(ctx, []LocalProcessSource{
		{ServiceID: "broken", Enabled: true, Spec: LocalProcessSpec{ServiceID: "broken", Command: []string{"/nonexistent/binary"}, Directory: t.TempDir(), McpPath: "/mcp"}},
		{ServiceID: "healthy", Enabled: true, Spec: LocalProcessSpec{ServiceID: "healthy", Command: sleeper(), Directory: t.TempDir(), McpPath: "/mcp"}},
	})
	if err != nil {
		t.Fatalf("Reconcile must not fail as a whole: %v", err)
	}
	// The failing service is left out of the active set, the healthy one is in.
	if len(active) != 1 || active[0].ServiceID != "healthy" {
		t.Fatalf("active = %+v, want only the healthy service", active)
	}
	if provider.ReconcileError("broken") == nil {
		t.Error("the failure must be recorded for the service that failed")
	}
	if provider.ReconcileError("healthy") != nil {
		t.Error("a healthy service must have no recorded error")
	}
	// A later successful reconcile clears it.
	if _, err := provider.Reconcile(ctx, []LocalProcessSource{
		{ServiceID: "broken", Enabled: true, Spec: LocalProcessSpec{ServiceID: "broken", Command: sleeper(), Directory: t.TempDir(), McpPath: "/mcp"}},
	}); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if provider.ReconcileError("broken") != nil {
		t.Error("a recovered service must clear its recorded error")
	}
}
