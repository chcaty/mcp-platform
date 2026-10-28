package sourcecatalog

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/mcp-platform/contracts"
)

// TestSyncMaterializesTheSelectedDirectories pins what mcpSelection means now
// that the sparse checkout is go-git's work: the selected top-level directories
// reach Materialize, in a deterministic order.
//
// It replaces the `sparse-checkout init --cone` / `set --skip-checks` command
// assertions. Those described a `git` invocation; what the catalog actually
// promises is which paths a selected checkout contains, which
// TestServiceUsesMCPSelectionForSparseCheckoutAndScan verifies against a real
// repository.
func TestSyncMaterializesTheSelectedDirectories(t *testing.T) {
	selection, err := parseSelectedMCPs(&contracts.MCPSelection{
		MCPIDs: []string{"weather-mcp", "orders-mcp"},
	})
	if err != nil {
		t.Fatalf("parseSelectedMCPs: %v", err)
	}
	git := newFakeGit()
	service, _ := seededSyncService(t, git)
	spec := contracts.RepositorySpec{
		ID: "repo", URL: "https://example.com/repo.git", Ref: "main",
		Auth: contracts.RepositoryAuthHTTPSToken, Enabled: true,
		MCPSelection: &contracts.MCPSelection{MCPIDs: selection.IDs()},
	}
	if _, err := service.Put(context.Background(), spec); err != nil {
		t.Fatalf("Put: %v", err)
	}

	if git.cloned != 1 || git.fetched != 1 {
		t.Fatalf("cloned = %d, fetched = %d, want one of each", git.cloned, git.fetched)
	}
	want := [][]string{{"orders-mcp", "weather-mcp"}}
	if !reflect.DeepEqual(git.selections, want) {
		t.Fatalf("selection = %v, want %v", git.selections, want)
	}
	if len(git.commits) != 1 || git.commits[0] != fakeCommit {
		t.Fatalf("materialized commits = %v, want %s", git.commits, fakeCommit)
	}
}

func TestSyncUsesLocallyAvailablePinnedCommitWithoutFetch(t *testing.T) {
	git := newFakeGit()
	git.cloned = 1
	git.remoteURL = "https://example.com/repo.git"
	service, _ := seededSyncService(t, git)
	if err := service.Sync(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	fetched := git.fetched
	entry := service.syncCheckout(context.Background(), contracts.RepositorySpec{
		ID: "repo", URL: git.remoteURL, Ref: fakeCommit,
		Auth: contracts.RepositoryAuthHTTPSToken, Enabled: true,
	})
	if entry.Error != "" || entry.Checkout == nil || entry.Checkout.Commit != fakeCommit {
		t.Fatalf("pinned checkout = %+v", entry)
	}
	if git.fetched != fetched {
		t.Fatalf("pinned commit caused another fetch: before=%d after=%d", fetched, git.fetched)
	}
}

// TestSyncWithoutSelectionMaterializesEverything checks that clearing
// mcpSelection hands Materialize no filter, which is what restores a full
// checkout.
func TestSyncWithoutSelectionMaterializesEverything(t *testing.T) {
	git := newFakeGit()
	service, _ := seededSyncService(t, git)
	spec := contracts.RepositorySpec{
		ID: "repo", URL: "https://example.com/repo.git", Ref: "main",
		Auth: contracts.RepositoryAuthHTTPSToken, Enabled: true,
	}
	if _, err := service.Put(context.Background(), spec); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if len(git.selections) != 1 || len(git.selections[0]) != 0 {
		t.Fatalf("selection = %v, want an unfiltered materialize", git.selections)
	}
}

// TestSyncReusesAnExistingCheckout pins the clone-once behaviour: the second
// sync has to open the checkout and fetch, because re-cloning would throw away
// the object database every catalog sync just paid for.
func TestSyncReusesAnExistingCheckout(t *testing.T) {
	git := newFakeGit()
	service, _ := seededSyncService(t, git)
	spec := contracts.RepositorySpec{
		ID: "repo", URL: "https://example.com/repo.git", Ref: "main",
		Auth: contracts.RepositoryAuthHTTPSToken, Enabled: true,
	}
	for attempt := 0; attempt < 2; attempt++ {
		if _, err := service.Put(context.Background(), spec); err != nil {
			t.Fatalf("Put: %v", err)
		}
	}
	if git.cloned != 1 {
		t.Fatalf("cloned = %d, want 1", git.cloned)
	}
	if git.fetched != 2 {
		t.Fatalf("fetched = %d, want 2", git.fetched)
	}
}

// TestSyncReportsMaterializeFailure checks that a checkout failure lands in the
// catalog entry rather than aborting the whole sync, and keeps naming the
// operation the operator would recognise.
func TestSyncReportsMaterializeFailure(t *testing.T) {
	git := newFakeGit()
	git.materializeErr = errors.New("tree entry \"../escape\" escapes the export root")
	service, _ := seededSyncService(t, git)
	spec := contracts.RepositorySpec{
		ID: "repo", URL: "https://example.com/repo.git", Ref: "main",
		Auth: contracts.RepositoryAuthHTTPSToken, Enabled: true,
	}
	view, err := service.Put(context.Background(), spec)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if view.Checkout == nil || !strings.Contains(view.Checkout.Error, "git checkout failed") {
		t.Fatalf("checkout = %+v, want a reported checkout failure", view.Checkout)
	}
}

// TestResolveCommitPrefersTheRemoteBranch pins the candidate order: an
// unqualified ref means the branch, a refs/tags/ ref means the tag, and a raw
// 40-character SHA means that commit.
func TestResolveCommitPrefersTheRemoteBranch(t *testing.T) {
	other := "89abcdef0123456789abcdef0123456789abcdef"
	cases := map[string]string{
		"main":            "refs/remotes/origin/main",
		"refs/heads/main": "refs/remotes/origin/main",
		"refs/tags/v1":    "refs/tags/v1",
		"v1":              "refs/tags/v1",
		fakeCommit:        fakeCommit,
	}
	for ref, resolved := range cases {
		git := newFakeGit()
		git.resolutions[resolved] = fakeCommit
		hash, err := resolveCommit(git, ref)
		if err != nil {
			t.Fatalf("resolveCommit(%q): %v", ref, err)
		}
		if hash != fakeCommit {
			t.Fatalf("resolveCommit(%q) = %s, want %s", ref, hash, fakeCommit)
		}
	}

	// A branch always wins over a tag of the same name, as it does in Git.
	git := newFakeGit()
	git.resolutions["refs/tags/main"] = other
	hash, err := resolveCommit(git, "main")
	if err != nil {
		t.Fatalf("resolveCommit(main): %v", err)
	}
	if hash != fakeCommit {
		t.Fatalf("resolveCommit(main) = %s, want the branch %s", hash, fakeCommit)
	}

	// Nothing resolves: the ref is reported, because a build pinned to an
	// unresolved ref must not fall back to the default branch.
	git = newFakeGit()
	if _, err := resolveCommit(git, "nope"); err == nil || !strings.Contains(err.Error(), "could not be resolved") {
		t.Fatalf("error = %v, want an unresolved ref report", err)
	}
}

// TestResolveCommitAcceptsTagObjects covers the annotated-tag case: a tag ref
// resolves to the tag object, and the catalogue must pin the commit it points
// at, not the tag's own hash.
func TestResolveCommitAcceptsTagObjects(t *testing.T) {
	// Resolve is the seam here; go-git's own peeling is covered by the
	// repository integration test against a real checkout.
	git := newFakeGit()
	hash, err := resolveCommit(git, "refs/tags/v1")
	if err != nil {
		t.Fatalf("resolveCommit: %v", err)
	}
	if hash != fakeCommit {
		t.Fatalf("resolveCommit = %s, want %s", hash, fakeCommit)
	}
	if plumbing.NewHash(hash).IsZero() {
		t.Fatal("resolved commit is the zero hash")
	}
}
