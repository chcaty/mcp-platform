package catalog

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
	testfiles "github.com/mcp-platform/manager/internal/testfixture/files"
)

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
func TestResolveBuildSourceKeepsRegisteredSnapshotWhenPinned(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	origin := t.TempDir()
	gitCommand(t, origin, "init", "--quiet", "--initial-branch=main")
	testfiles.Write(t, origin, "svc/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, origin, "svc/mcp.yaml", "id: svc\nruntime:\n  port: 8080\n")
	gitCommand(t, origin, "add", "-A")
	gitCommand(t, origin, "commit", "--quiet", "-m", "main")
	mainCommit := gitCommand(t, origin, "rev-parse", "HEAD")
	gitCommand(t, origin, "checkout", "--quiet", "-b", "release")
	testfiles.Write(t, origin, "svc/mcp.yaml", "id: svc\nruntime:\n  port: 9090\n")
	gitCommand(t, origin, "add", "-A")
	gitCommand(t, origin, "commit", "--quiet", "-m", "release")
	releaseCommit := gitCommand(t, origin, "rev-parse", "HEAD")
	gitCommand(t, origin, "checkout", "--quiet", "main")

	root := t.TempDir()
	store := docstore.NewFile[Document](filepath.Join(root, "catalog.json"), DefaultDocument, NormalizeDocument)
	service := New(Options{Root: filepath.Join(root, "repositories"), Store: store})
	ctx := context.Background()
	if _, err := service.Put(ctx, contracts.RepositorySpec{ID: "demo", URL: origin, Auth: contracts.RepositoryAuthHTTPSToken, Ref: "main", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	resolved, repositoryURL, err := service.ResolveBuildSource(ctx, "demo", "svc", "release")
	if err != nil {
		t.Fatal(err)
	}
	if repositoryURL != origin || resolved.Commit != releaseCommit || resolved.Runtime.Port != 9090 {
		t.Fatalf("resolved explicit ref to %+v, want release commit %s", resolved, releaseCommit)
	}
	view, err := service.Get(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if view.Spec.Ref != "main" || view.Checkout.Commit != mainCommit {
		t.Fatalf("explicit ref changed registered snapshot: %+v", view)
	}
	gitCommand(t, origin, "commit", "--quiet", "--allow-empty", "-m", "advance main")
	next := gitCommand(t, origin, "rev-parse", "HEAD")
	resolved, repositoryURL, err = service.ResolveBuildSource(ctx, "demo", "svc", "")
	if err != nil || repositoryURL != origin || resolved.Commit != next || resolved.Runtime.Port != 8080 {
		t.Fatalf("configured ref resolved to %+v in %q: %v", resolved, repositoryURL, err)
	}
	view, err = service.Get(ctx, "demo")
	if err != nil || view.Checkout.Commit != next {
		t.Fatalf("configured build did not refresh the catalog: %+v %v", view, err)
	}
}

// Service syncs a real local repository: clone, fetch, ref resolution and scan.
func TestServiceSyncsLocalRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	origin := t.TempDir()
	gitCommand(t, origin, "init", "--quiet", "--initial-branch=main")
	testfiles.Write(t, origin, "svc/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, origin, "svc/mcp.yaml", "id: svc\nruntime:\n  port: 8080\n")
	gitCommand(t, origin, "add", "-A")
	gitCommand(t, origin, "commit", "--quiet", "-m", "initial")
	gitCommand(t, origin, "tag", "v1")
	head := gitCommand(t, origin, "rev-parse", "HEAD")

	root := t.TempDir()
	store := docstore.NewFile[Document](
		filepath.Join(root, "catalog.json"),
		DefaultDocument,
		NormalizeDocument,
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
	mcp, err := service.FindMCP(ctx, "demo", "svc")
	if err != nil || mcp == nil {
		t.Fatalf("FindMCP = %+v, %v", mcp, err)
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
	testfiles.Write(t, origin, "README.md", "# monorepo\n")
	for _, id := range []string{"orders-mcp", "weather-mcp"} {
		testfiles.Write(t, origin, id+"/Dockerfile", "FROM scratch\n")
		testfiles.Write(t, origin, id+"/mcp.yaml", "id: "+id+"\nruntime:\n  port: 8080\n")
	}
	gitCommand(t, origin, "add", "-A")
	gitCommand(t, origin, "commit", "--quiet", "-m", "initial")

	root := t.TempDir()
	store := docstore.NewFile[Document](
		filepath.Join(root, "catalog.json"),
		DefaultDocument,
		NormalizeDocument,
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
	testfiles.Write(t, origin, "weather-mcp/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, origin, "weather-mcp/mcp.yaml", "id: weather\nruntime:\n  port: 8080\n")
	// A sibling that merely shares a prefix must stay out of an exact match.
	testfiles.Write(t, origin, "weather-mcp-v2/mcp.yaml", "id: weather-v2\nruntime:\n  port: 8080\n")
	// A manifest nested under a directory that declares none of its own: the
	// scanner descends there, and the cone materialized the whole `grouped`
	// subtree, so the selection names the top-level directory and the manifest
	// below it comes along.
	testfiles.Write(t, origin, "grouped/nested/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, origin, "grouped/nested/mcp.yaml", "id: nested\nruntime:\n  port: 8081\n")
	gitCommand(t, origin, "add", "-A")
	gitCommand(t, origin, "commit", "--quiet", "-m", "initial")

	root := t.TempDir()
	store := docstore.NewFile[Document](
		filepath.Join(root, "catalog.json"),
		DefaultDocument,
		NormalizeDocument,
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
