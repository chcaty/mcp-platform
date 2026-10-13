package catalog

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
	gossh "golang.org/x/crypto/ssh"
)

// writeFixture creates a fixture file below root.
func writeFixture(t *testing.T, root, relative, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create fixture directory for %s: %v", relative, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write fixture %s: %v", relative, err)
	}
}

// scanFixture scans a checkout root with the test namespace.
func scanFixture(t *testing.T, root string) ScanResult {
	t.Helper()
	result, err := Scan(ScanOptions{
		RepoID:                "demo",
		Commit:                "0123456789abcdef0123456789abcdef01234567",
		Root:                  root,
		DefaultImageNamespace: "registry.local/mcp",
	})
	if err != nil {
		t.Fatalf("Scan(%s): %v", root, err)
	}
	return result
}

// onlyMcp returns the single scanned MCP of a result.
func onlyMcp(t *testing.T, result ScanResult) contracts.CatalogMcp {
	t.Helper()
	if len(result.Mcps) != 1 {
		t.Fatalf("expected exactly one MCP, got %d (issues: %+v)", len(result.Mcps), result.Issues)
	}
	return result.Mcps[0]
}

// 1. A directory with no manifest yields an MCP entry with all documented defaults.
func TestScanAppliesDefaultsWithoutManifest(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "Dockerfile", "FROM scratch\n")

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
	writeFixture(t, root, "weather/Dockerfile", "FROM scratch\n")
	writeFixture(t, root, "weather/mcp.yaml", strings.Join([]string{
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
	writeFixture(t, root, "weather/Dockerfile", "FROM scratch\n")
	writeFixture(t, root, "weather/mcp.yaml", strings.Join([]string{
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
	writeFixture(t, root, "conflict/Dockerfile", "FROM scratch\n")
	writeFixture(t, root, "conflict/mcp.yaml", strings.Join([]string{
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
	writeFixture(t, root, "badport/Dockerfile", "FROM scratch\n")
	writeFixture(t, root, "badport/mcp.yaml", "runtime:\n  port: 0\n")
	writeFixture(t, root, "badid/Dockerfile", "FROM scratch\n")
	writeFixture(t, root, "badid/mcp.yaml", "id: \"Bad Id!\"\n")
	writeFixture(t, root, "badyaml/Dockerfile", "FROM scratch\n")
	writeFixture(t, root, "badyaml/mcp.yaml", "runtime: [\n")
	writeFixture(t, root, "nofile/mcp.yaml", "id: nofile\n")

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
	writeFixture(t, root, "Dockerfile", "FROM scratch\n")
	writeFixture(t, root, "server.py", "print(1)\n")

	first := onlyMcp(t, scanFixture(t, root)).SourceRevision
	if first == "" {
		t.Fatal("sourceRevision is empty, want a content fingerprint")
	}

	writeFixture(t, root, "server.py", "print(2)\n")
	second := onlyMcp(t, scanFixture(t, root)).SourceRevision
	if first == second {
		t.Error("sourceRevision did not change with the build context content")
	}

	writeFixture(t, root, "node_modules/dependency/index.js", "module.exports = 1\n")
	third := onlyMcp(t, scanFixture(t, root)).SourceRevision
	if second != third {
		t.Error("sourceRevision changed for a dependency cache that is not a build input")
	}
}

// An mcp.json manifest is read with the same parser and defaults.
func TestScanReadsJSONManifest(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "svc/Dockerfile", "FROM scratch\n")
	writeFixture(t, root, "svc/mcp.json", `{"id":"svc","displayName":"JSON Service","runtime":{"port":7000,"mcpPath":"/j"}}`)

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

// DiscoverSources keeps only directories that declare a development section.
func TestDiscoverSources(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "local-tool/Dockerfile", "FROM scratch\n")
	writeFixture(t, root, "local-tool/mcp.yaml", strings.Join([]string{
		"id: local-tool",
		"displayName: Local Tool",
		"development:",
		"  runtime: python",
		"  startCommand:",
		"    - python",
		"    - server.py",
		"",
	}, "\n"))
	writeFixture(t, root, "deploy-only/Dockerfile", "FROM scratch\n")
	writeFixture(t, root, "deploy-only/mcp.yaml", "id: deploy-only\n")

	sources, err := DiscoverSources(root)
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

// gitCommand runs a git command in a directory, failing the test on error.
func gitCommand(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	command.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=catalog test", "GIT_AUTHOR_EMAIL=catalog@example.com",
		"GIT_COMMITTER_NAME=catalog test", "GIT_COMMITTER_EMAIL=catalog@example.com",
	)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

// An explicit build ref must not replace the registered catalog snapshot.
func TestResolveMcpAtRefKeepsRegisteredSnapshot(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	origin := t.TempDir()
	gitCommand(t, origin, "init", "--quiet", "--initial-branch=main")
	writeFixture(t, origin, "svc/Dockerfile", "FROM scratch\n")
	writeFixture(t, origin, "svc/mcp.yaml", "id: svc\nruntime:\n  port: 8080\n")
	gitCommand(t, origin, "add", "-A")
	gitCommand(t, origin, "commit", "--quiet", "-m", "main")
	mainCommit := gitCommand(t, origin, "rev-parse", "HEAD")
	gitCommand(t, origin, "checkout", "--quiet", "-b", "release")
	writeFixture(t, origin, "svc/mcp.yaml", "id: svc\nruntime:\n  port: 9090\n")
	gitCommand(t, origin, "add", "-A")
	gitCommand(t, origin, "commit", "--quiet", "-m", "release")
	releaseCommit := gitCommand(t, origin, "rev-parse", "HEAD")
	gitCommand(t, origin, "checkout", "--quiet", "main")

	root := t.TempDir()
	store := database.NewFileDocStore[CatalogDocument](filepath.Join(root, "catalog.json"), NewCatalogDocument, NormalizeCatalogDocument)
	service := New(Options{Root: filepath.Join(root, "repositories"), Store: store})
	ctx := context.Background()
	if _, err := service.Put(ctx, contracts.RepositorySpec{ID: "demo", URL: origin, Auth: contracts.RepositoryAuthHTTPSToken, Ref: "main", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	resolved, err := service.ResolveMcpAtRef(ctx, "demo", "svc", "release")
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Commit != releaseCommit || resolved.Runtime.Port != 9090 {
		t.Fatalf("resolved explicit ref to %+v, want release commit %s", resolved, releaseCommit)
	}
	view, err := service.Get(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if view.Spec.Ref != "main" || view.Checkout.Commit != mainCommit {
		t.Fatalf("explicit ref changed registered snapshot: %+v", view)
	}
}

// Service syncs a real local repository: clone, fetch, ref resolution and scan.
func TestServiceSyncsLocalRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	origin := t.TempDir()
	gitCommand(t, origin, "init", "--quiet", "--initial-branch=main")
	writeFixture(t, origin, "svc/Dockerfile", "FROM scratch\n")
	writeFixture(t, origin, "svc/mcp.yaml", "id: svc\nruntime:\n  port: 8080\n")
	gitCommand(t, origin, "add", "-A")
	gitCommand(t, origin, "commit", "--quiet", "-m", "initial")
	gitCommand(t, origin, "tag", "v1")
	head := gitCommand(t, origin, "rev-parse", "HEAD")

	root := t.TempDir()
	store := database.NewFileDocStore[CatalogDocument](
		filepath.Join(root, "catalog.json"),
		NewCatalogDocument,
		NormalizeCatalogDocument,
	)
	service := New(Options{Root: filepath.Join(root, "repositories"), Store: store})
	ctx := context.Background()

	spec := contracts.RepositorySpec{
		ID:      "demo",
		URL:     origin,
		Auth:    contracts.RepositoryAuthHTTPSToken,
		Ref:     "refs/heads/main",
		Enabled: true,
	}
	view, err := service.Put(ctx, spec)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if view.Checkout == nil || view.Checkout.Commit != head {
		t.Fatalf("checkout = %+v, want commit %s", view.Checkout, head)
	}

	entry, err := service.Entry(ctx, "demo")
	if err != nil {
		t.Fatalf("Entry: %v", err)
	}
	if entry == nil || entry.Error != "" {
		t.Fatalf("entry = %+v, want a clean entry", entry)
	}
	if _, ok := entry.Mcps["svc"]; !ok {
		t.Fatalf("mcps = %+v, want the scanned svc service", entry.Mcps)
	}
	mcp, err := service.FindMcp(ctx, "demo", "svc")
	if err != nil || mcp == nil {
		t.Fatalf("FindMcp = %+v, %v", mcp, err)
	}
	if !strings.HasSuffix(mcp.ImageRepository, "/svc") {
		t.Errorf("imageRepository = %q, want a namespace-prefixed svc image", mcp.ImageRepository)
	}

	// A fully-qualified tag ref and a raw SHA must resolve to the same commit.
	for _, ref := range []string{"refs/tags/v1", head, "main", "v1"} {
		spec.Ref = ref
		view, err := service.Put(ctx, spec)
		if err != nil {
			t.Fatalf("Put(%s): %v", ref, err)
		}
		if view.Checkout == nil || view.Checkout.Commit != head {
			t.Errorf("ref %q resolved to %+v, want commit %s", ref, view.Checkout, head)
		}
	}

	// An unknown ref is reported in the entry instead of failing the sync.
	spec.Ref = "does-not-exist"
	if _, err := service.Put(ctx, spec); err != nil {
		t.Fatalf("Put(unknown ref) returned an error: %v", err)
	}
	broken, err := service.Entry(ctx, "demo")
	if err != nil {
		t.Fatalf("Entry: %v", err)
	}
	if broken == nil || !strings.Contains(broken.Error, "could not be resolved") {
		t.Errorf("entry error = %+v, want an unresolved ref report", broken)
	}

	if err := service.Remove(ctx, "demo"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	views, err := service.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(views) != 0 {
		t.Errorf("List = %+v, want no repositories after Remove", views)
	}
	if _, err := os.Stat(service.CheckoutDirectory("demo")); !os.IsNotExist(err) {
		t.Errorf("checkout directory still exists after Remove: %v", err)
	}
}

func TestServiceUsesMCPSelectionForSparseCheckoutAndScan(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	origin := t.TempDir()
	gitCommand(t, origin, "init", "--quiet", "--initial-branch=main")
	// A root-level file is part of the cone-mode contract: a sparse checkout
	// keeps every root file and only filters top-level *directories*. go-git's
	// own sparse support would drop this one, because it filters the index with a
	// plain string prefix.
	writeFixture(t, origin, "README.md", "# monorepo\n")
	for _, id := range []string{"orders-mcp", "weather-mcp"} {
		writeFixture(t, origin, id+"/Dockerfile", "FROM scratch\n")
		writeFixture(t, origin, id+"/mcp.yaml", "id: "+id+"\nruntime:\n  port: 8080\n")
	}
	gitCommand(t, origin, "add", "-A")
	gitCommand(t, origin, "commit", "--quiet", "-m", "initial")

	root := t.TempDir()
	store := database.NewFileDocStore[CatalogDocument](
		filepath.Join(root, "catalog.json"),
		NewCatalogDocument,
		NormalizeCatalogDocument,
	)
	service := New(Options{Root: filepath.Join(root, "repositories"), Store: store})
	ctx := context.Background()
	spec := contracts.RepositorySpec{
		ID: "selected", URL: origin, Auth: contracts.RepositoryAuthHTTPSToken, Ref: "main", Enabled: true,
		MCPSelection: &contracts.MCPSelection{MCPIDs: []string{"weather-mcp"}},
	}
	if _, err := service.Put(ctx, spec); err != nil {
		t.Fatalf("Put(selected): %v", err)
	}
	checkout := service.CheckoutDirectory(spec.ID)
	if _, err := os.Stat(filepath.Join(checkout, "weather-mcp", "mcp.yaml")); err != nil {
		t.Fatalf("selected MCP was not checked out: %v", err)
	}
	if _, err := os.Stat(filepath.Join(checkout, "orders-mcp")); !os.IsNotExist(err) {
		t.Fatalf("unselected MCP exists in sparse worktree: %v", err)
	}
	if _, err := os.Stat(filepath.Join(checkout, "README.md")); err != nil {
		t.Fatalf("a sparse checkout must keep root-level files: %v", err)
	}
	entry, err := service.Entry(ctx, spec.ID)
	if err != nil || entry == nil || len(entry.Mcps) != 1 {
		t.Fatalf("Entry = %+v, %v", entry, err)
	}
	if _, ok := entry.Mcps["weather-mcp"]; !ok {
		t.Fatalf("scanned MCPs = %+v, want weather-mcp only", entry.Mcps)
	}

	spec.MCPSelection = &contracts.MCPSelection{MCPIDs: []string{"missing-mcp"}}
	missing, err := service.Put(ctx, spec)
	if err != nil {
		t.Fatalf("Put(missing selection): %v", err)
	}
	if missing.Checkout == nil || len(missing.Checkout.Issues) != 1 || missing.Checkout.Issues[0].Subdir != "missing-mcp" {
		t.Fatalf("missing selection issues = %+v", missing.Checkout)
	}

	// Clearing the selection disables sparse checkout and restores the complete
	// worktree on the next sync.
	spec.MCPSelection = nil
	if _, err := service.Put(ctx, spec); err != nil {
		t.Fatalf("Put(full): %v", err)
	}
	if _, err := os.Stat(filepath.Join(checkout, "orders-mcp", "mcp.yaml")); err != nil {
		t.Fatalf("full checkout did not restore orders-mcp: %v", err)
	}
	entry, err = service.Entry(ctx, spec.ID)
	if err != nil || entry == nil || len(entry.Mcps) != 2 {
		t.Fatalf("full Entry = %+v, %v", entry, err)
	}
}

// TestSelectionMatchesTheDirectoryNameNotTheManifestID pins the decoupling that
// makes the feature usable on a monorepo.
//
// The selection names top-level directories, so a directory is pulled and
// scanned because the operator named it — never because of the `id` its mcp.yaml
// declares. Those differ routinely (`weather-mcp/` holding `id: weather`), and
// while the two were required to agree the selection could only ever work on a
// repository whose directory names happened to equal their manifest ids.
func TestSelectionMatchesTheDirectoryNameNotTheManifestID(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	origin := t.TempDir()
	gitCommand(t, origin, "init", "--quiet", "--initial-branch=main")
	// The directory name and the manifest id deliberately disagree.
	writeFixture(t, origin, "weather-mcp/Dockerfile", "FROM scratch\n")
	writeFixture(t, origin, "weather-mcp/mcp.yaml", "id: weather\nruntime:\n  port: 8080\n")
	// A sibling that merely shares a prefix must stay out of an exact match.
	writeFixture(t, origin, "weather-mcp-v2/mcp.yaml", "id: weather-v2\nruntime:\n  port: 8080\n")
	// A manifest nested under a directory that declares none of its own: the
	// scanner descends there, and the cone materialized the whole `grouped`
	// subtree, so the selection names the top-level directory and the manifest
	// below it comes along.
	writeFixture(t, origin, "grouped/nested/Dockerfile", "FROM scratch\n")
	writeFixture(t, origin, "grouped/nested/mcp.yaml", "id: nested\nruntime:\n  port: 8081\n")
	gitCommand(t, origin, "add", "-A")
	gitCommand(t, origin, "commit", "--quiet", "-m", "initial")

	root := t.TempDir()
	store := database.NewFileDocStore[CatalogDocument](
		filepath.Join(root, "catalog.json"),
		NewCatalogDocument,
		NormalizeCatalogDocument,
	)
	service := New(Options{Root: filepath.Join(root, "repositories"), Store: store})
	ctx := context.Background()
	spec := contracts.RepositorySpec{
		ID: "by-directory", URL: origin, Auth: contracts.RepositoryAuthHTTPSToken, Ref: "main", Enabled: true,
		MCPSelection: &contracts.MCPSelection{MCPIDs: []string{"weather-mcp", "grouped"}},
	}
	if _, err := service.Put(ctx, spec); err != nil {
		t.Fatalf("Put: %v", err)
	}

	checkout := service.CheckoutDirectory(spec.ID)
	if _, err := os.Stat(filepath.Join(checkout, "weather-mcp", "mcp.yaml")); err != nil {
		t.Fatalf("the selected directory was not checked out: %v", err)
	}
	if _, err := os.Stat(filepath.Join(checkout, "weather-mcp-v2")); !os.IsNotExist(err) {
		t.Fatalf("a prefix-sharing sibling was checked out: %v", err)
	}

	entry, err := service.Entry(ctx, spec.ID)
	if err != nil || entry == nil {
		t.Fatalf("Entry = %+v, %v", entry, err)
	}
	// Keyed by the manifest id, which here is nothing like the directory name.
	weather, ok := entry.Mcps["weather"]
	if !ok {
		t.Fatalf("the selected directory's MCP is missing: %+v", entry.Mcps)
	}
	if weather.Subdir != "weather-mcp" {
		t.Fatalf("Subdir = %q, want the selected directory", weather.Subdir)
	}
	if _, ok := entry.Mcps["nested"]; !ok {
		t.Fatalf("a manifest below the selected directory was dropped: %+v", entry.Mcps)
	} else if entry.Mcps["nested"].Subdir != "grouped/nested" {
		t.Fatalf("nested Subdir = %q, want grouped/nested", entry.Mcps["nested"].Subdir)
	}
	if _, ok := entry.Mcps["weather-v2"]; ok {
		t.Fatalf("an unselected directory leaked into the catalog: %+v", entry.Mcps)
	}
	if len(entry.Checkout.Issues) != 0 {
		t.Fatalf("a selection that matches a real directory must not report issues: %+v", entry.Checkout.Issues)
	}
}

// testSSHKey is a generated OpenSSH private key written to disk, together with
// the fingerprint a caller can check the parsed result against.
type testSSHKey struct {
	path        string
	pem         string
	fingerprint string
}

// writeTestSSHKey writes a real, parseable OpenSSH private key.
//
// It has to be real now: the credential path parses key material in process with
// golang.org/x/crypto/ssh, where it used to hand a file path to the ssh binary
// and never look at the bytes.
func writeTestSSHKey(t *testing.T, directory string) testSSHKey {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate test key: %v", err)
	}
	block, err := gossh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatalf("marshal test key: %v", err)
	}
	encoded := pem.EncodeToMemory(block)
	path := filepath.Join(directory, "id_ed25519")
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatalf("write test key: %v", err)
	}
	signer, err := gossh.NewSignerFromKey(private)
	if err != nil {
		t.Fatalf("signer from test key: %v", err)
	}
	return testSSHKey{path: path, pem: string(encoded), fingerprint: gossh.FingerprintSHA256(signer.PublicKey())}
}

// sshAuthFingerprint returns the fingerprint of the key an SSH auth method signs
// with, so a test can prove *which* key was selected.
func sshAuthFingerprint(t *testing.T, auth transport.AuthMethod) string {
	t.Helper()
	publicKeys, ok := auth.(*gitssh.PublicKeys)
	if !ok {
		t.Fatalf("auth = %T, want *ssh.PublicKeys", auth)
	}
	return gossh.FingerprintSHA256(publicKeys.Signer.PublicKey())
}

// TestCredentialEnvironment pins how each credential mode authenticates now that
// no git (and no ssh) process is involved: an https token becomes HTTP basic
// auth, and an ssh key becomes an in-process signer.
func TestCredentialEnvironment(t *testing.T) {
	service := newCredentialTestService(t)
	credentials, err := service.credentialEnvironment(context.Background(), contracts.RepositorySpec{
		ID:        "demo",
		Auth:      contracts.RepositoryAuthHTTPSToken,
		Username:  "ci",
		SecretRef: "env:CATALOG_TEST_TOKEN",
	})
	if err != nil {
		t.Fatalf("credentialEnvironment(https-token): %v", err)
	}
	basic, ok := credentials.auth.(*githttp.BasicAuth)
	if !ok {
		t.Fatalf("auth = %T, want *http.BasicAuth", credentials.auth)
	}
	// The token is the password, exactly as the http.extraheader the old
	// implementation injected carried it.
	if basic.Username != "ci" || basic.Password != "s3cret" {
		t.Fatalf("basic auth = %q/%q, want ci/s3cret", basic.Username, basic.Password)
	}

	// A repository without a secret authenticates anonymously rather than
	// failing: a public repository is a normal configuration.
	anonymous, err := service.credentialEnvironment(context.Background(), contracts.RepositorySpec{
		ID: "demo", Auth: contracts.RepositoryAuthHTTPSToken,
	})
	if err != nil {
		t.Fatalf("credentialEnvironment(anonymous): %v", err)
	}
	if anonymous.auth != nil {
		t.Fatalf("auth = %#v, want none", anonymous.auth)
	}

	// The default https user matches the old `oauth2` fallback, which is what a
	// token-protected registry expects when no username is configured.
	def, err := service.credentialEnvironment(context.Background(), contracts.RepositorySpec{
		ID: "demo", Auth: contracts.RepositoryAuthHTTPSToken, SecretRef: "env:CATALOG_TEST_TOKEN",
	})
	if err != nil {
		t.Fatalf("credentialEnvironment(default user): %v", err)
	}
	if basic, ok := def.auth.(*githttp.BasicAuth); !ok || basic.Username != "oauth2" {
		t.Fatalf("auth = %#v, want the oauth2 default user", def.auth)
	}

	key := writeTestSSHKey(t, t.TempDir())
	t.Setenv(PlatformSSHSecretEnv, "env:CATALOG_TEST_KEY")
	t.Setenv("CATALOG_TEST_KEY", key.pem)
	// The repository's own secretRef is deliberately ignored for ssh-key.
	credentials, err = service.credentialEnvironment(context.Background(), contracts.RepositorySpec{
		ID:        "demo",
		Auth:      contracts.RepositoryAuthSSHKey,
		URL:       "git@example.com:org/repo.git",
		SecretRef: "env:CATALOG_TEST_IGNORED_SECRET",
	})
	if err != nil {
		t.Fatalf("credentialEnvironment(ssh-key): %v", err)
	}
	if got := sshAuthFingerprint(t, credentials.auth); got != key.fingerprint {
		t.Fatalf("signed with %s, want the platform secret %s", got, key.fingerprint)
	}
	// The user comes from the remote URL, which is where the ssh binary used to
	// read it from.
	publicKeys := credentials.auth.(*gitssh.PublicKeys)
	if publicKeys.User != "git" {
		t.Fatalf("ssh user = %q, want git", publicKeys.User)
	}
	// A host key policy is mandatory: go-git's default (known_hosts only) would
	// reject every host in a fresh container, where the old accept-new did not.
	if publicKeys.HostKeyCallback == nil {
		t.Fatal("SSH auth must carry a host key policy")
	}

	// An unparseable key is reported here rather than as an opaque
	// authentication failure inside the transport.
	t.Setenv("CATALOG_TEST_KEY", "not a key")
	if _, err := service.credentialEnvironment(context.Background(), contracts.RepositorySpec{
		ID: "demo", Auth: contracts.RepositoryAuthSSHKey, URL: "git@example.com:org/repo.git",
	}); err == nil {
		t.Fatal("an unparseable key must be reported")
	}
}

// credentialTestService builds a catalog service with no store, for the
// credential-environment tests only.
func newCredentialTestService(t *testing.T) *Service {
	t.Helper()
	t.Setenv("CATALOG_TEST_TOKEN", "s3cret")
	return New(Options{Root: t.TempDir()})
}

// sshKeyProviderStub resolves the key paths a catalogue pull may use.
type sshKeyProviderStub struct {
	repositoryKeyPath string
	platformKeyPath   string
	err               error
}

func (s sshKeyProviderStub) RepositoryKeyPath(context.Context, string) (string, error) {
	return s.repositoryKeyPath, s.err
}

func (s sshKeyProviderStub) PlatformPrivateKeyPath(context.Context) (string, error) {
	return s.platformKeyPath, s.err
}

// TestCredentialEnvironmentPrefersTheRepositoryKey pins the precedence the Go
// implementation was missing entirely: it only ever used MCP_GIT_SSH_SECRET, so
// a per-repository deploy key generated by the Console and pasted into Gitea
// never took effect, and the platform-managed fallback key was never used when
// no secret was configured.
func TestCredentialEnvironmentPrefersTheRepositoryKey(t *testing.T) {
	repositoryKey := writeTestSSHKey(t, t.TempDir())
	platformKey := writeTestSSHKey(t, t.TempDir())
	operatorKey := writeTestSSHKey(t, t.TempDir())
	t.Setenv(PlatformSSHSecretEnv, "env:CATALOG_TEST_KEY")
	t.Setenv("CATALOG_TEST_KEY", operatorKey.pem)

	spec := contracts.RepositorySpec{ID: "demo", Auth: contracts.RepositoryAuthSSHKey, URL: "git@example.com:org/repo.git"}

	// The repository's own deploy key wins, even though both an operator secret
	// and a platform key exist.
	service := New(Options{Root: t.TempDir(), SSHKeys: sshKeyProviderStub{repositoryKeyPath: repositoryKey.path}})
	credentials, err := service.credentialEnvironment(context.Background(), spec)
	if err != nil {
		t.Fatalf("credentialEnvironment: %v", err)
	}
	if got := sshAuthFingerprint(t, credentials.auth); got != repositoryKey.fingerprint {
		t.Fatalf("signed with %s, want the repository key %s", got, repositoryKey.fingerprint)
	}
	// The managed file is read directly, so loading credentials must leave it alone.
	if _, err := os.Stat(repositoryKey.path); err != nil {
		t.Fatalf("the managed key file must remain in place: %v", err)
	}

	// The operator secret wins over the platform-managed key.
	service = New(Options{Root: t.TempDir(), SSHKeys: sshKeyProviderStub{platformKeyPath: platformKey.path}})
	credentials, err = service.credentialEnvironment(context.Background(), spec)
	if err != nil {
		t.Fatalf("credentialEnvironment: %v", err)
	}
	if got := sshAuthFingerprint(t, credentials.auth); got != operatorKey.fingerprint {
		t.Fatalf("signed with %s, want the operator secret %s", got, operatorKey.fingerprint)
	}

	// Without an operator secret the platform-managed key is the fallback.
	t.Setenv(PlatformSSHSecretEnv, "")
	credentials, err = service.credentialEnvironment(context.Background(), spec)
	if err != nil {
		t.Fatalf("credentialEnvironment: %v", err)
	}
	if got := sshAuthFingerprint(t, credentials.auth); got != platformKey.fingerprint {
		t.Fatalf("signed with %s, want the platform-managed key %s", got, platformKey.fingerprint)
	}

	// A missing managed file is an error rather than an unauthenticated pull:
	// the transport would otherwise report an opaque authentication failure.
	service = New(Options{Root: t.TempDir(), SSHKeys: sshKeyProviderStub{platformKeyPath: filepath.Join(t.TempDir(), "absent")}})
	if _, err := service.credentialEnvironment(context.Background(), spec); err == nil {
		t.Fatal("a missing managed key must be reported")
	}
}

// WatchSources reports a change once a new service directory appears.
func TestWatchSourcesReportsChanges(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "first/Dockerfile", "FROM scratch\n")
	writeFixture(t, root, "first/mcp.yaml", "id: first\ndevelopment:\n  startCommand:\n    - run\n")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changes := make(chan []DiscoveredSource, 8)
	watcher, err := WatchSources(ctx, SourceWatchOptions{
		Root:     root,
		Interval: 20 * time.Millisecond,
		OnChange: func(sources []DiscoveredSource) {
			select {
			case changes <- sources:
			default:
			}
		},
	})
	if err != nil {
		t.Fatalf("WatchSources: %v", err)
	}
	defer func() {
		if err := watcher.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	writeFixture(t, root, "second/Dockerfile", "FROM scratch\n")
	writeFixture(t, root, "second/mcp.yaml", "id: second\ndevelopment:\n  startCommand:\n    - run\n")

	deadline := time.After(5 * time.Second)
	for {
		select {
		case sources := <-changes:
			if len(sources) == 2 {
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for the source watcher to report the new service")
		}
	}
}

func TestWatchSourcesRetriesFailedReconcileWithoutAnotherChange(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	attempts := make(chan int, 3)
	count := 0
	watcher, err := WatchSources(ctx, SourceWatchOptions{
		Root: root, Interval: 20 * time.Millisecond, RetryInterval: 20 * time.Millisecond,
		OnChangeErr: func([]DiscoveredSource) error {
			count++
			attempts <- count
			if count == 1 {
				return fmt.Errorf("temporary failure")
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()
	writeFixture(t, root, "weather/mcp.yaml", "id: weather\n")
	for want := 1; want <= 2; want++ {
		select {
		case got := <-attempts:
			if got != want {
				t.Fatalf("attempt = %d, want %d", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for attempt %d", want)
		}
	}
}

// The public API is fixed: other packages compile against exactly these
// signatures, so pin them at compile time.
var (
	_ func(Options) *Service                                                 = New
	_ func() string                                                          = PlatformSecretRef
	_ func(ScanOptions) (ScanResult, error)                                  = Scan
	_ func(string, string, contracts.McpRuntimeSpec) []contracts.McpEndpoint = ResolveEndpoints
	_ func(string) ([]DiscoveredSource, error)                               = DiscoverSources
	_ func(context.Context, SourceWatchOptions) (*SourceWatcher, error)      = WatchSources

	_ func(context.Context) error                                                          = (*Service)(nil).Load
	_ func(context.Context) ([]contracts.CatalogEntryView, error)                          = (*Service)(nil).List
	_ func(context.Context, string) (*contracts.CatalogEntryView, error)                   = (*Service)(nil).Get
	_ func(context.Context, string) (*CatalogEntry, error)                                 = (*Service)(nil).Entry
	_ func(context.Context, contracts.RepositorySpec) (*contracts.CatalogEntryView, error) = (*Service)(nil).Put
	_ func(context.Context, string) error                                                  = (*Service)(nil).Remove
	_ func(context.Context, []string) error                                                = (*Service)(nil).Sync
	_ func(string) string                                                                  = (*Service)(nil).CheckoutDirectory
	_ func(context.Context, string, string) (*contracts.CatalogMcp, error)                 = (*Service)(nil).FindMcp
	_ func() error                                                                         = (*SourceWatcher)(nil).Close

	_ = CatalogDocument{Version: 0, Repositories: nil, Checkouts: nil}
	_ = CatalogEntry{Spec: contracts.RepositorySpec{}, Checkout: nil, Mcps: nil, Error: ""}
	_ = Options{Root: "", Store: nil, RepositoryIDPattern: nil}
	_ = ScanOptions{RepoID: "", Commit: "", Root: "", DefaultImageNamespace: ""}
	_ = ScanIssue{Path: "", Message: ""}
	_ = ScanResult{Mcps: nil, Issues: nil}
	_ = DiscoveredSource{ID: "", Directory: "", ManifestPath: "", DisplayName: ""}
	_ = SourceWatchOptions{Root: "", Interval: 0, OnChange: nil}
)

// TestDiscoverSourcesCarriesTheDeploymentSpec pins what the supervisor needs.
//
// The discovery used to report only an id, a directory and a manifest path, so
// nothing could start the service: the start command, the runtime, the declared
// port, the env file and the HTTP paths all stayed in the manifest. The Console's
// runtime-config editor needs the same fields, which is why they are part of the
// discovered source rather than re-read per use.
func TestDiscoverSourcesCarriesTheDeploymentSpec(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "local-tool/Dockerfile", "FROM scratch\n")
	writeFixture(t, root, "local-tool/mcp.yaml", strings.Join([]string{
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

	sources, err := DiscoverSources(root)
	if err != nil {
		t.Fatalf("DiscoverSources: %v", err)
	}
	if len(sources) != 1 {
		t.Fatalf("sources = %+v, want one", sources)
	}
	source := sources[0]
	if source.HealthPath != "/healthz" || source.McpPath != "/rpc" {
		t.Errorf("paths = %q/%q, want the manifest's runtime paths", source.HealthPath, source.McpPath)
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
	writeFixture(t, root, "bare/Dockerfile", "FROM scratch\n")
	writeFixture(t, root, "bare/mcp.yaml", "id: bare\ndevelopment:\n  startCommand:\n    - run\n")

	sources, err := DiscoverSources(root)
	if err != nil {
		t.Fatalf("DiscoverSources: %v", err)
	}
	if len(sources) != 1 {
		t.Fatalf("sources = %+v, want one", sources)
	}
	if sources[0].HealthPath != "/health" || sources[0].McpPath != "/mcp" {
		t.Errorf("paths = %q/%q, want the platform defaults", sources[0].HealthPath, sources[0].McpPath)
	}
	if sources[0].DisplayName != "bare" {
		t.Errorf("displayName = %q, want the id as the fallback", sources[0].DisplayName)
	}
	if sources[0].Deployment.Runtime != "auto" {
		t.Errorf("runtime = %q, want auto", sources[0].Deployment.Runtime)
	}
}
