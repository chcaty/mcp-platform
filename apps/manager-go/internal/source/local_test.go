package source

import (
	"path/filepath"
	"strings"
	"testing"

	testfiles "github.com/mcp-platform/manager/internal/testfixture/files"
)

// DiscoverLocal keeps only directories that declare a development section.
func TestDiscoverSources(t *testing.T) {
	root := t.TempDir()
	testfiles.Write(t, root, "local-tool/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, root, "local-tool/mcp.yaml", strings.Join([]string{
		"id: local-tool",
		"displayName: Local Tool",
		"development:",
		"  runtime: python",
		"  startCommand:",
		"    - python",
		"    - server.py",
		"",
	}, "\n"))
	testfiles.Write(t, root, "deploy-only/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, root, "deploy-only/mcp.yaml", "id: deploy-only\n")

	sources, err := DiscoverLocal(root)
	if err != nil {
		t.Fatalf("DiscoverSources: %v", err)
	}
	if len(sources) != 1 {
		t.Fatalf("sources = %+v, want exactly the local-tool service", sources)
	}
	source := sources[0]
	if source.ID != "local-tool" || source.DisplayName != "Local Tool" {
		t.Errorf("source = %+v, want local-tool/Local Tool", source)
	}
	if source.Directory != filepath.Join(root, "local-tool") {
		t.Errorf("directory = %q, want %q", source.Directory, filepath.Join(root, "local-tool"))
	}
	if source.ManifestPath != filepath.Join(root, "local-tool", "mcp.yaml") {
		t.Errorf("manifestPath = %q, want the manifest below the service directory", source.ManifestPath)
	}
}

// TestDiscoverSourcesCarriesTheDeploymentSpec pins what the supervisor needs.
//
// The discovery used to report only an id, a directory and a manifest path, so
// nothing could start the service: the start command, the runtime, the declared
// port, the env file and the HTTP paths all stayed in the manifest. The Console's
// runtime-config editor needs the same fields, which is why they are part of the
// discovered source rather than re-read per use.
func TestDiscoverSourcesCarriesTheDeploymentSpec(t *testing.T) {
	root := t.TempDir()
	testfiles.Write(t, root, "local-tool/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, root, "local-tool/mcp.yaml", strings.Join([]string{
		"id: local-tool",
		"displayName: Local Tool",
		"runtime:",
		"  port: 8080",
		"  healthPath: /healthz",
		"  mcpPath: /rpc",
		"  env:",
		"    FROM_RUNTIME: runtime",
		"    SHARED: runtime",
		"development:",
		"  runtime: node",
		"  port: 4711",
		"  startCommand:",
		"    - node",
		"    - server.mjs",
		"  envFile: .env.local",
		"  inheritEnv:",
		"    - CI",
		"  env:",
		"    FROM_DEVELOPMENT: development",
		"    SHARED: development",
		"",
	}, "\n"))

	sources, err := DiscoverLocal(root)
	if err != nil {
		t.Fatalf("DiscoverSources: %v", err)
	}
	if len(sources) != 1 {
		t.Fatalf("sources = %+v, want one", sources)
	}
	source := sources[0]
	if source.HealthPath != "/healthz" || source.MCPPath != "/rpc" {
		t.Errorf("paths = %q/%q, want the manifest's runtime paths", source.HealthPath, source.MCPPath)
	}
	deployment := source.Deployment
	if deployment.Runtime != "node" || deployment.RequestedPort != 4711 {
		t.Errorf("deployment = %+v, want the declared runtime and port", deployment)
	}
	if len(deployment.StartCommand) != 2 || deployment.StartCommand[1] != "server.mjs" {
		t.Errorf("startCommand = %v", deployment.StartCommand)
	}
	// The development env overrides the runtime env, and both survive.
	if deployment.Env["FROM_RUNTIME"] != "runtime" || deployment.Env["FROM_DEVELOPMENT"] != "development" {
		t.Errorf("env = %v, want the runtime and development values merged", deployment.Env)
	}
	if deployment.Env["SHARED"] != "development" {
		t.Errorf("SHARED = %q, want the development value to win", deployment.Env["SHARED"])
	}
	// A relative envFile is resolved against the service directory: the
	// supervisor must read the file the manifest meant, not one relative to
	// whatever directory the Manager happens to run in.
	wantEnvFile := filepath.Join(source.Directory, ".env.local")
	if deployment.EnvFile != wantEnvFile {
		t.Errorf("envFile = %q, want %q", deployment.EnvFile, wantEnvFile)
	}
	if len(deployment.InheritEnv) != 1 || deployment.InheritEnv[0] != "CI" {
		t.Errorf("inheritEnv = %v", deployment.InheritEnv)
	}
}

// TestDiscoverSourcesDefaultsThePaths pins the defaults a manifest may omit.
func TestDiscoverSourcesDefaultsThePaths(t *testing.T) {
	root := t.TempDir()
	testfiles.Write(t, root, "bare/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, root, "bare/mcp.yaml", "id: bare\ndevelopment:\n  startCommand:\n    - run\n")

	sources, err := DiscoverLocal(root)
	if err != nil {
		t.Fatalf("DiscoverSources: %v", err)
	}
	if len(sources) != 1 {
		t.Fatalf("sources = %+v, want one", sources)
	}
	if sources[0].HealthPath != "/health" || sources[0].MCPPath != "/mcp" {
		t.Errorf("paths = %q/%q, want the platform defaults", sources[0].HealthPath, sources[0].MCPPath)
	}
	if sources[0].DisplayName != "bare" {
		t.Errorf("displayName = %q, want the id as the fallback", sources[0].DisplayName)
	}
	if sources[0].Deployment.Runtime != "auto" {
		t.Errorf("runtime = %q, want auto", sources[0].Deployment.Runtime)
	}
}
