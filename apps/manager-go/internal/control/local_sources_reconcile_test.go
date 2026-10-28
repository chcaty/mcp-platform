package control

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	localhosting "github.com/mcp-platform/manager/internal/hosting/local"
)

// TestLocalSourceHostDropsRegistrationsOfRemovedSources pins the other half of
// the synchronization: a directory that disappears takes its registration with
// it, or /api/servers would keep listing an endpoint nobody supervises.
func TestLocalSourceHostDropsRegistrationsOfRemovedSources(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	writeLocalSource(t, root, "alpha", "id: alpha\nruntime:\n  port: 8080\ndevelopment:\n  startCommand:\n    - run\n")
	writeLocalSource(t, root, "beta", "id: beta\nruntime:\n  port: 8080\ndevelopment:\n  startCommand:\n    - run\n")

	harness := newLocalSourceHarness(t, root)
	harness.host = localhosting.New(localhosting.Options{
		Directory: root, Supervisor: harness.provider, Registry: harness.registry, Config: harness.config,
	})
	harness.reconcile(t, ctx)
	if registered := harness.registry.registered(); len(registered) != 2 {
		t.Fatalf("registered = %v, want both services", registered)
	}

	if err := os.RemoveAll(filepath.Join(root, "alpha")); err != nil {
		t.Fatal(err)
	}
	harness.reconcile(t, ctx)
	if registered := harness.registry.registered(); len(registered) != 1 || registered[0] != "beta" {
		t.Fatalf("registered = %v, want only beta", registered)
	}
	if removed := harness.registry.removedIDs(); len(removed) != 1 || removed[0] != "alpha" {
		t.Fatalf("removed = %v, want alpha", removed)
	}
}

// TestLocalSourceHostLeavesConfiguredServicesAlone pins that a discovered id the
// operator also configured by hand is never registered from here: the platform
// configuration owns it, and a second registration would race the operator's own
// definition.
func TestLocalSourceHostLeavesConfiguredServicesAlone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	writeLocalSource(t, root, "weather", "id: weather\nruntime:\n  port: 8080\ndevelopment:\n  startCommand:\n    - run\n")

	harness := newLocalSourceHarness(t, root)
	if err := harness.config.SetServer(ctx, "weather", contracts.McpServerConfig{
		DisplayName: "Configured", Transport: "http", URL: "https://weather.internal/mcp", Enabled: true,
	}); err != nil {
		t.Fatalf("SetServer: %v", err)
	}
	harness.host = localhosting.New(localhosting.Options{
		Directory: root, Supervisor: harness.provider, Registry: harness.registry, Config: harness.config,
	})
	harness.reconcile(t, ctx)
	if registered := harness.registry.registered(); len(registered) != 0 {
		t.Fatalf("registered = %v, want the configured id left to the platform configuration", registered)
	}
}

// TestLocalSourceHostAppliesConsoleOverrides pins that the Console's environment
// overrides reach the child's spec, including the `remove` kind.
func TestLocalSourceHostAppliesConsoleOverrides(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	writeLocalSource(t, root, "weather", strings.Join([]string{
		"id: weather",
		"runtime:",
		"  port: 8080",
		"development:",
		"  startCommand:",
		"    - run",
		"  env:",
		"    KEEP: from-manifest",
		"    DROP: from-manifest",
		"",
	}, "\n"))

	harness := newLocalSourceHarness(t, root)
	if err := harness.overrides.Set(ctx, "weather", contracts.DeploymentEnvOverrides{
		"ADDED": {Kind: "literal", Value: "from-console"},
		"KEEP":  {Kind: "literal", Value: "from-console"},
		"DROP":  {Kind: "remove"},
	}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	harness.host = localhosting.New(localhosting.Options{
		Directory: root, Supervisor: harness.provider, Config: harness.config, Overrides: harness.overrides,
	})

	harness.reconcile(t, ctx)
	sets := harness.provider.desiredSets()
	if len(sets) != 1 {
		t.Fatalf("desired sets = %+v", sets)
	}
	environment := sets[0][0].Spec.Env
	if environment["ADDED"] != "from-console" || environment["KEEP"] != "from-console" {
		t.Errorf("env = %v, want the Console values applied", environment)
	}
	if _, present := environment["DROP"]; present {
		t.Errorf("env = %v, want the removed key gone", environment)
	}
}

// TestLocalSourceHostKeepsThePlatformConfigurationAuthoritative pins the
// precedence rule: an id the operator configured by hand is never taken over by
// a discovered service.
func TestLocalSourceHostKeepsThePlatformConfigurationAuthoritative(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	writeLocalSource(t, root, "weather", "id: weather\nruntime:\n  port: 8080\ndevelopment:\n  startCommand:\n    - run\n")

	harness := newLocalSourceHarness(t, root)
	if err := harness.config.SetServer(ctx, "weather", contracts.McpServerConfig{
		DisplayName: "Configured Weather", Transport: "http", URL: "https://weather.internal/mcp", Enabled: true,
	}); err != nil {
		t.Fatalf("SetServer: %v", err)
	}
	harness.host = localhosting.New(localhosting.Options{
		Directory: root, Supervisor: harness.provider, Config: harness.config,
	})

	// The route merge is asserted through ConfigRoutes here: the host must not
	// publish its own entry for a configured id, and the publish path gives the
	// configuration priority anyway.
	harness.reconcile(t, ctx)
	config := harness.config.Get()
	servers := ConfigRoutes(config)
	if servers["weather"].URL != "https://weather.internal/mcp" {
		t.Fatalf("servers = %+v, want the configured endpoint", servers["weather"])
	}
}

// TestLocalSourceHostReportsDiscoveryAndSupervisorFailures pins the failure
// contract: neither a broken source tree nor a failing supervisor is fatal, and
// both are reported.
func TestLocalSourceHostReportsDiscoveryAndSupervisorFailures(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	writeLocalSource(t, root, "weather", "id: weather\nruntime:\n  port: 8080\ndevelopment:\n  startCommand:\n    - run\n")

	harness := newLocalSourceHarness(t, root)
	harness.provider.fail = errors.New("supervisor is unavailable")
	harness.host = localhosting.New(localhosting.Options{
		Directory: root, Supervisor: harness.provider, Config: harness.config,
	})
	if _, err := harness.host.Reconcile(ctx); err == nil {
		t.Fatal("a supervisor failure must be reported")
	}

	// A host without a supervisor cannot host anything, and says so.
	empty := localhosting.New(localhosting.Options{Directory: root})
	if _, err := empty.Reconcile(ctx); err == nil {
		t.Fatal("a host without a supervisor must refuse to reconcile")
	}

	// The last known set survives a failure, so a transient error does not blank
	// the Console.
	harness.provider.fail = nil
	if _, err := harness.host.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	before := harness.host.Configs()
	harness.provider.fail = errors.New("supervisor is unavailable again")
	if _, err := harness.host.Reconcile(ctx); err == nil {
		t.Fatal("the second failure must be reported too")
	}
	after := harness.host.Configs()
	if len(after) != len(before) {
		t.Fatalf("configs = %+v, want the previous set kept", after)
	}
}

// TestLocalSourceHostKeepsAServiceFailureIsolated pins that one service failing
// leaves the others registered.
func TestLocalSourceHostKeepsAServiceFailureIsolated(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	writeLocalSource(t, root, "alpha", "id: alpha\nruntime:\n  port: 8080\ndevelopment:\n  startCommand:\n    - run\n")
	writeLocalSource(t, root, "beta", "id: beta\nruntime:\n  port: 8080\ndevelopment:\n  startCommand:\n    - run\n")

	harness := newLocalSourceHarness(t, root)
	harness.provider.errors["alpha"] = errors.New("alpha failed to start")
	harness.host = localhosting.New(localhosting.Options{
		Directory: root, Supervisor: harness.provider, Config: harness.config,
	})
	configs := harness.reconcile(t, ctx)
	if len(configs) != 2 {
		t.Fatalf("configs = %+v, want both services published", configs)
	}
	if err := harness.host.ServiceError("alpha"); err == nil {
		t.Fatal("the failing service must report its error")
	}
	if err := harness.host.ServiceError("beta"); err != nil {
		t.Fatalf("beta error = %v, want none", err)
	}
}

func TestLocalSourceHostRetriesFailedPublicationAndRemoval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	writeLocalSource(t, root, "weather", "id: weather\nruntime:\n  port: 8080\ndevelopment:\n  startCommand:\n    - run\n")
	harness := newLocalSourceHarness(t, root)
	publishErr := errors.New("gateway unavailable")
	publishAttempts := 0
	harness.host = localhosting.New(localhosting.Options{
		Directory: root, Supervisor: harness.provider, Registry: harness.registry,
		Publish: func(context.Context) error {
			publishAttempts++
			if publishAttempts == 1 {
				return publishErr
			}
			return nil
		},
	})
	if _, err := harness.host.Reconcile(ctx); !errors.Is(err, publishErr) {
		t.Fatalf("first reconcile error = %v, want publication failure", err)
	}
	if _, err := harness.host.Reconcile(ctx); err != nil {
		t.Fatalf("publication retry: %v", err)
	}
	catalogErr := errors.New("catalog unavailable")
	harness.host.SetCatalogRefresh(func() error { return catalogErr })
	if _, err := harness.host.Reconcile(ctx); !errors.Is(err, catalogErr) {
		t.Fatalf("catalog refresh error = %v, want failure", err)
	}
	harness.host.SetCatalogRefresh(nil)

	harness.registry.removeErr = errors.New("registry unavailable")
	if err := os.RemoveAll(filepath.Join(root, "weather")); err != nil {
		t.Fatal(err)
	}
	if _, err := harness.host.Reconcile(ctx); err == nil || !strings.Contains(err.Error(), "registry unavailable") {
		t.Fatalf("removal error = %v, want registry failure", err)
	}
	if got := harness.registry.registered(); len(got) != 1 {
		t.Fatalf("registered after failed removal = %v, want weather", got)
	}
	harness.registry.removeErr = nil
	if _, err := harness.host.Reconcile(ctx); err != nil {
		t.Fatalf("removal retry: %v", err)
	}
	if got := harness.registry.registered(); len(got) != 0 {
		t.Fatalf("registered after retry = %v, want none", got)
	}
}

func TestLocalSourceHostReloadsOnlyChangedLocalRegistration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	manifest := "id: weather\ndisplayName: Weather\nruntime:\n  port: 8080\ndevelopment:\n  startCommand: [run]\n"
	writeLocalSource(t, root, "weather", manifest)
	harness := newLocalSourceHarness(t, root)
	harness.host = localhosting.New(localhosting.Options{
		Directory: root, Supervisor: harness.provider, Registry: harness.registry, Config: harness.config,
	})
	harness.reconcile(t, ctx)
	harness.reconcile(t, ctx)
	if count := harness.registry.countReloads("weather"); count != 1 {
		t.Fatalf("unchanged source reloads = %d, want 1", count)
	}

	writeLocalSource(t, root, "weather", strings.Replace(manifest, "Weather", "Weather Updated", 1))
	harness.reconcile(t, ctx)
	if count := harness.registry.countReloads("weather"); count != 2 {
		t.Fatalf("changed source reloads = %d, want 2", count)
	}

	if err := harness.config.SetServer(ctx, "weather", contracts.McpServerConfig{
		DisplayName: "Operator Weather", Transport: "http", URL: "https://weather.example/mcp", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	harness.reconcile(t, ctx)
	if count := harness.registry.countReloads("weather"); count != 2 {
		t.Fatalf("operator-owned service reloads = %d, want 2", count)
	}
	if err := harness.config.DeleteServer(ctx, "weather"); err != nil {
		t.Fatal(err)
	}
	harness.reconcile(t, ctx)
	if count := harness.registry.countReloads("weather"); count != 3 {
		t.Fatalf("restored local service reloads = %d, want 3", count)
	}
}
