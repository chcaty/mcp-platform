package source

import (
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	testfiles "github.com/mcp-platform/manager/internal/testfixture/files"
)

// 1. A directory with no manifest yields an MCP entry with all documented defaults.
func TestScanAppliesDefaultsWithoutManifest(t *testing.T) {
	root := t.TempDir()
	testfiles.Write(t, root, "Dockerfile", "FROM scratch\n")

	result := scanFixture(t, root)
	if len(result.Issues) != 0 {
		t.Fatalf("expected no issues, got %+v", result.Issues)
	}
	mcp := onlyMcp(t, result)

	if mcp.ID != "demo" {
		t.Errorf("id = %q, want %q (repository id fallback at the checkout root)", mcp.ID, "demo")
	}
	if mcp.DisplayName != "demo" {
		t.Errorf("displayName = %q, want %q", mcp.DisplayName, "demo")
	}
	if mcp.Subdir != "" || mcp.ManifestPath != "" {
		t.Errorf("subdir/manifestPath = %q/%q, want empty for a Dockerfile-only root", mcp.Subdir, mcp.ManifestPath)
	}
	if mcp.Build.Context != "." || mcp.Build.Dockerfile != "Dockerfile" {
		t.Errorf("build = %+v, want context %q dockerfile %q", mcp.Build, ".", "Dockerfile")
	}
	if mcp.Runtime.Port != 8080 {
		t.Errorf("runtime.port = %d, want 8080", mcp.Runtime.Port)
	}
	if mcp.Runtime.HealthPath != "/health" {
		t.Errorf("runtime.healthPath = %q, want %q", mcp.Runtime.HealthPath, "/health")
	}
	if mcp.Runtime.McpPath != "/mcp" {
		t.Errorf("runtime.mcpPath = %q, want %q", mcp.Runtime.McpPath, "/mcp")
	}
	if mcp.ImageRepository != "registry.local/mcp/demo" {
		t.Errorf("imageRepository = %q, want %q", mcp.ImageRepository, "registry.local/mcp/demo")
	}
	if !mcp.DockerfilePresent {
		t.Error("dockerfilePresent = false, want true")
	}
	if mcp.SourceRevision == "" {
		t.Error("sourceRevision is empty, want a content fingerprint")
	}
	if mcp.RepoID != "demo" || mcp.Commit != "0123456789abcdef0123456789abcdef01234567" {
		t.Errorf("repoId/commit = %q/%q, want demo/0123...4567", mcp.RepoID, mcp.Commit)
	}
	if len(mcp.Endpoints) != 0 {
		t.Errorf("endpoints = %+v, want none", mcp.Endpoints)
	}
}

// 2. An mcp.yaml declaring id/displayName/build/runtime is parsed and applied.
func TestScanParsesManifest(t *testing.T) {
	root := t.TempDir()
	testfiles.Write(t, root, "weather/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, root, "weather/mcp.yaml", strings.Join([]string{
		"id: weather",
		"displayName: Weather Service",
		"build:",
		"  context: .",
		"  dockerfile: Dockerfile",
		"runtime:",
		"  port: 9000",
		"  healthPath: /healthz",
		"  mcpPath: /api/mcp",
		"",
	}, "\n"))

	result := scanFixture(t, root)
	if len(result.Issues) != 0 {
		t.Fatalf("expected no issues, got %+v", result.Issues)
	}
	mcp := onlyMcp(t, result)

	if mcp.ID != "weather" || mcp.DisplayName != "Weather Service" {
		t.Errorf("id/displayName = %q/%q, want weather/Weather Service", mcp.ID, mcp.DisplayName)
	}
	if mcp.Subdir != "weather" || mcp.ManifestPath != "weather/mcp.yaml" {
		t.Errorf("subdir/manifestPath = %q/%q, want weather/weather/mcp.yaml", mcp.Subdir, mcp.ManifestPath)
	}
	if mcp.Build.Context != "." || mcp.Build.Dockerfile != "Dockerfile" {
		t.Errorf("build = %+v, want the declared context and dockerfile", mcp.Build)
	}
	if mcp.Runtime.Port != 9000 {
		t.Errorf("runtime.port = %d, want 9000", mcp.Runtime.Port)
	}
	if mcp.Runtime.HealthPath != "/healthz" {
		t.Errorf("runtime.healthPath = %q, want %q", mcp.Runtime.HealthPath, "/healthz")
	}
	if mcp.Runtime.McpPath != "/api/mcp" {
		t.Errorf("runtime.mcpPath = %q, want %q", mcp.Runtime.McpPath, "/api/mcp")
	}
	if mcp.ImageRepository != "registry.local/mcp/weather" {
		t.Errorf("imageRepository = %q, want %q", mcp.ImageRepository, "registry.local/mcp/weather")
	}
}

// 3. runtime.endpoints with two entries resolves to two endpoints with the
// default id/displayName, and ResolveEndpoints returns nil for a single one.
func TestScanResolvesEndpoints(t *testing.T) {
	root := t.TempDir()
	testfiles.Write(t, root, "weather/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, root, "weather/mcp.yaml", strings.Join([]string{
		"displayName: Weather Service",
		"runtime:",
		"  port: 8080",
		"  endpoints:",
		"    - path: /mcp1",
		"    - path: /order/api/v1",
		"      displayName: Orders",
		"",
	}, "\n"))

	result := scanFixture(t, root)
	if len(result.Issues) != 0 {
		t.Fatalf("expected no issues, got %+v", result.Issues)
	}
	mcp := onlyMcp(t, result)

	if mcp.Runtime.McpPath != "" {
		t.Errorf("runtime.mcpPath = %q, want empty in multi-endpoint mode", mcp.Runtime.McpPath)
	}
	if len(mcp.Runtime.Endpoints) != 2 {
		t.Fatalf("declared endpoints = %+v, want two", mcp.Runtime.Endpoints)
	}
	if len(mcp.Endpoints) != 2 {
		t.Fatalf("resolved endpoints = %+v, want two", mcp.Endpoints)
	}
	want := []contracts.McpEndpoint{
		{ID: "weather-mcp1", DisplayName: "Weather Service (/mcp1)", Path: "/mcp1"},
		{ID: "weather-order-api-v1", DisplayName: "Orders", Path: "/order/api/v1"},
	}
	for index, expected := range want {
		if mcp.Endpoints[index] != expected {
			t.Errorf("endpoints[%d] = %+v, want %+v", index, mcp.Endpoints[index], expected)
		}
	}

	single := contracts.McpRuntimeSpec{Port: 8080, McpPath: "/mcp"}
	if resolved := ResolveEndpoints("weather", "Weather Service", single); resolved != nil {
		t.Errorf("ResolveEndpoints(single) = %+v, want nil", resolved)
	}
	multi := contracts.McpRuntimeSpec{Port: 8080, Endpoints: []contracts.McpEndpointSpec{{Path: "/a"}, {Path: "/b"}}}
	resolved := ResolveEndpoints("weather", "Weather Service", multi)
	if len(resolved) != 2 || resolved[0].ID != "weather-a" || resolved[1].ID != "weather-b" {
		t.Errorf("ResolveEndpoints(multi) = %+v, want weather-a and weather-b", resolved)
	}
	if resolved[0].DisplayName != "Weather Service (/a)" {
		t.Errorf("displayName = %q, want %q", resolved[0].DisplayName, "Weather Service (/a)")
	}
}

// 4. mcpPath and endpoints declared together is a scan issue.
func TestScanReportsMcpPathAndEndpointsConflict(t *testing.T) {
	root := t.TempDir()
	testfiles.Write(t, root, "conflict/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, root, "conflict/mcp.yaml", strings.Join([]string{
		"runtime:",
		"  port: 8080",
		"  mcpPath: /mcp",
		"  endpoints:",
		"    - path: /a",
		"    - path: /b",
		"",
	}, "\n"))

	result := scanFixture(t, root)
	if len(result.Mcps) != 0 {
		t.Fatalf("expected no MCPs, got %+v", result.Mcps)
	}
	if len(result.Issues) != 1 {
		t.Fatalf("expected one issue, got %+v", result.Issues)
	}
	issue := result.Issues[0]
	if issue.Path != "conflict" {
		t.Errorf("issue path = %q, want %q", issue.Path, "conflict")
	}
	if !strings.Contains(issue.Message, "not both") || !strings.Contains(issue.Message, "runtime.endpoints") {
		t.Errorf("issue message = %q, want the mcpPath/endpoints conflict", issue.Message)
	}
}

// 5. Invalid manifests are reported as issues rather than crashing.
func TestScanReportsInvalidManifests(t *testing.T) {
	root := t.TempDir()
	testfiles.Write(t, root, "badport/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, root, "badport/mcp.yaml", "runtime:\n  port: 0\n")
	testfiles.Write(t, root, "badid/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, root, "badid/mcp.yaml", "id: \"Bad Id!\"\n")
	testfiles.Write(t, root, "badyaml/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, root, "badyaml/mcp.yaml", "runtime: [\n")
	testfiles.Write(t, root, "nofile/mcp.yaml", "id: nofile\n")

	result := scanFixture(t, root)
	if len(result.Mcps) != 0 {
		t.Fatalf("expected no MCPs, got %+v", result.Mcps)
	}
	if len(result.Issues) != 4 {
		t.Fatalf("expected four issues, got %+v", result.Issues)
	}
	messages := map[string]string{}
	for _, issue := range result.Issues {
		messages[issue.Path] = issue.Message
	}
	if message, ok := messages["badport"]; !ok || !strings.Contains(message, "runtime.port") {
		t.Errorf("badport issue = %q, want a runtime.port finding", message)
	}
	if message, ok := messages["badid"]; !ok || !strings.Contains(message, "id must match") {
		t.Errorf("badid issue = %q, want an id pattern finding", message)
	}
	if message, ok := messages["badyaml"]; !ok || !strings.HasPrefix(message, "mcp.yaml:") {
		t.Errorf("badyaml issue = %q, want a YAML parse finding", message)
	}
	if message, ok := messages["nofile"]; !ok || !strings.Contains(message, "is missing") {
		t.Errorf("nofile issue = %q, want a missing Dockerfile finding", message)
	}
}

// The source revision fingerprints the build context but ignores dependency
// caches such as node_modules.
func TestScanSourceRevisionTracksBuildContext(t *testing.T) {
	root := t.TempDir()
	testfiles.Write(t, root, "Dockerfile", "FROM scratch\n")
	testfiles.Write(t, root, "server.py", "print(1)\n")

	first := onlyMcp(t, scanFixture(t, root)).SourceRevision
	if first == "" {
		t.Fatal("sourceRevision is empty, want a content fingerprint")
	}

	testfiles.Write(t, root, "server.py", "print(2)\n")
	second := onlyMcp(t, scanFixture(t, root)).SourceRevision
	if first == second {
		t.Error("sourceRevision did not change with the build context content")
	}

	testfiles.Write(t, root, "node_modules/dependency/index.js", "module.exports = 1\n")
	third := onlyMcp(t, scanFixture(t, root)).SourceRevision
	if second != third {
		t.Error("sourceRevision changed for a dependency cache that is not a build input")
	}
}

// An mcp.json manifest is read with the same parser and defaults.
func TestScanReadsJSONManifest(t *testing.T) {
	root := t.TempDir()
	testfiles.Write(t, root, "svc/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, root, "svc/mcp.json", `{"id":"svc","displayName":"JSON Service","runtime":{"port":7000,"mcpPath":"/j"}}`)

	result := scanFixture(t, root)
	if len(result.Issues) != 0 {
		t.Fatalf("expected no issues, got %+v", result.Issues)
	}
	mcp := onlyMcp(t, result)
	if mcp.ID != "svc" || mcp.DisplayName != "JSON Service" {
		t.Errorf("id/displayName = %q/%q, want svc/JSON Service", mcp.ID, mcp.DisplayName)
	}
	if mcp.ManifestPath != "svc/mcp.json" {
		t.Errorf("manifestPath = %q, want %q", mcp.ManifestPath, "svc/mcp.json")
	}
	if mcp.Runtime.Port != 7000 || mcp.Runtime.McpPath != "/j" {
		t.Errorf("runtime = %+v, want port 7000 and mcpPath /j", mcp.Runtime)
	}
}
