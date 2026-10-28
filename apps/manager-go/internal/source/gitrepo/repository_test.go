package gitrepo

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
	"github.com/go-git/go-git/v5/plumbing/transport/server"
)

// newBareSource builds a bare repository — the shape a plain local path or a
// file:// remote usually has — with `main`, `feature` and a `v1` tag.
func newBareSource(t *testing.T) (*git.Repository, string, plumbing.Hash, plumbing.Hash) {
	t.Helper()
	directory := t.TempDir()
	repository, err := git.PlainInit(directory, true)
	if err != nil {
		t.Fatalf("init bare repository: %v", err)
	}
	tree := storeTree(t, repository, nil)
	main := storeCommit(t, repository, tree, "main")
	feature := storeCommit(t, repository, tree, "feature")
	for name, hash := range map[plumbing.ReferenceName]plumbing.Hash{
		plumbing.NewBranchReferenceName("main"):    main,
		plumbing.NewBranchReferenceName("feature"): feature,
		plumbing.NewTagReferenceName("v1"):         main,
	} {
		if err := repository.Storer.SetReference(plumbing.NewHashReference(name, hash)); err != nil {
			t.Fatalf("set %s: %v", name, err)
		}
	}
	return repository, directory, main, feature
}

func TestNetworkCloneFetchesOnlySelectedShallowRef(t *testing.T) {
	source, sourceDirectory, _, feature := newBareSource(t)
	tree := storeTree(t, source, nil)
	parent := storeCommit(t, source, tree, "old history")
	when := time.Unix(1700000000, 0).UTC()
	signature := object.Signature{Name: "Catalog Test", Email: "catalog@example.com", When: when}
	commit := &object.Commit{Author: signature, Committer: signature, Message: "new main", TreeHash: tree, ParentHashes: []plumbing.Hash{parent}}
	encoded := source.Storer.NewEncodedObject()
	if err := commit.Encode(encoded); err != nil {
		t.Fatal(err)
	}
	main, err := source.Storer.SetEncodedObject(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if err := source.Storer.SetReference(plumbing.NewHashReference(plumbing.NewBranchReferenceName("main"), main)); err != nil {
		t.Fatal(err)
	}
	remoteURL := gitDaemon(t, sourceDirectory)

	checkout, err := (Native{}).Clone(context.Background(), remoteURL, filepath.Join(t.TempDir(), "checkout"), "main", nil)
	if err != nil {
		t.Fatalf("clone selected main: %v", err)
	}
	if err := checkout.Fetch(context.Background(), "main", nil); err != nil {
		t.Fatalf("fetch selected main: %v", err)
	}
	if got, err := checkout.Resolve("refs/remotes/origin/main"); err != nil || got != main {
		t.Fatalf("main = %s, %v; want %s", got, err, main)
	}
	if _, err := checkout.Resolve("refs/remotes/origin/feature"); err == nil {
		t.Fatal("unselected feature branch was fetched")
	}
	if _, err := checkout.Resolve("refs/tags/v1"); err == nil {
		t.Fatal("unselected tag was fetched")
	}
	if _, err := checkout.Resolve(feature.String()); err == nil {
		t.Fatal("unselected feature commit was transferred")
	}
	if _, err := checkout.Resolve(parent.String()); err == nil {
		t.Fatal("parent history was transferred by the depth-one clone")
	}

	next := &object.Commit{Author: signature, Committer: signature, Message: "next main", TreeHash: tree, ParentHashes: []plumbing.Hash{main}}
	encoded = source.Storer.NewEncodedObject()
	if err := next.Encode(encoded); err != nil {
		t.Fatal(err)
	}
	updated, err := source.Storer.SetEncodedObject(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if err := source.Storer.SetReference(plumbing.NewHashReference(plumbing.NewBranchReferenceName("main"), updated)); err != nil {
		t.Fatal(err)
	}
	if err := checkout.Fetch(context.Background(), "main", nil); err != nil {
		t.Fatalf("fetch moved main: %v", err)
	}
	if got, err := checkout.Resolve("refs/remotes/origin/main"); err != nil || got != updated {
		t.Fatalf("moved main = %s, %v; want %s", got, err, updated)
	}
}

func TestPartialCloneFetchesOnlySelectedBlobs(t *testing.T) {
	source, sourceDirectory, _, _ := newBareSource(t)
	selectedBlob := storeBlob(t, source, "selected content")
	otherBlob := storeBlob(t, source, "unselected large content")
	selectedTree := storeTree(t, source, []object.TreeEntry{{Name: "mcp.yaml", Mode: filemode.Regular, Hash: selectedBlob}})
	otherTree := storeTree(t, source, []object.TreeEntry{{Name: "other.txt", Mode: filemode.Regular, Hash: otherBlob}})
	root := storeTree(t, source, []object.TreeEntry{
		{Name: "chosen", Mode: filemode.Dir, Hash: selectedTree},
		{Name: "unused", Mode: filemode.Dir, Hash: otherTree},
	})
	commit := storeCommit(t, source, root, "partial main")
	if err := source.Storer.SetReference(plumbing.NewHashReference(plumbing.NewBranchReferenceName("main"), commit)); err != nil {
		t.Fatal(err)
	}
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is required for the filtered transport integration test")
	}
	for key := range map[string]bool{"uploadpack.allowFilter": true, "uploadpack.allowReachableSHA1InWant": true} {
		if output, err := exec.Command(gitPath, "-C", sourceDirectory, "config", key, "true").CombinedOutput(); err != nil {
			t.Fatalf("enable %s: %v: %s", key, err, output)
		}
	}
	remoteURL := gitDaemon(t, sourceDirectory)
	checkoutDirectory := filepath.Join(t.TempDir(), "checkout")
	checkout, err := (Native{}).CloneSelected(context.Background(), remoteURL, checkoutDirectory, "main", []string{"chosen"}, nil)
	if err != nil {
		t.Fatalf("partial clone: %v", err)
	}
	if _, err := checkout.(*nativeRepository).repository.Storer.EncodedObject(plumbing.BlobObject, otherBlob); err == nil {
		t.Fatal("unselected blob was transferred")
	}
	if err := checkout.(*nativeRepository).repository.Storer.HasEncodedObject(selectedBlob); err == nil {
		t.Fatal("selected blob was transferred before hydration")
	}
	if err := checkout.(*nativeRepository).HydrateSelected(context.Background(), commit, []string{"chosen"}, nil); err != nil {
		t.Fatalf("hydrate selected blob: %v", err)
	}
	if err := checkout.Materialize(commit, []string{"chosen"}); err != nil {
		t.Fatalf("materialize selected tree: %v", err)
	}
	if err := checkout.(*nativeRepository).repository.Storer.HasEncodedObject(selectedBlob); err != nil {
		t.Fatalf("selected blob missing: %v", err)
	}
	if err := checkout.(*nativeRepository).repository.Storer.HasEncodedObject(otherBlob); err == nil {
		t.Fatal("unselected blob was transferred during hydration")
	}
	exportDirectory := filepath.Join(t.TempDir(), "build-source")
	if err := ExportTreeSelected(checkoutDirectory, commit.String(), exportDirectory, []string{"chosen"}); err != nil {
		t.Fatalf("export selected build source: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(exportDirectory, "chosen", "mcp.yaml")); err != nil || string(data) != "selected content" {
		t.Fatalf("exported selected content = %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(exportDirectory, "unused")); !os.IsNotExist(err) {
		t.Fatalf("unselected directory exported: %v", err)
	}
	updatedBlob := storeBlob(t, source, "updated selected content")
	updatedTree := storeTree(t, source, []object.TreeEntry{{Name: "mcp.yaml", Mode: filemode.Regular, Hash: updatedBlob}})
	updatedRoot := storeTree(t, source, []object.TreeEntry{
		{Name: "chosen", Mode: filemode.Dir, Hash: updatedTree},
		{Name: "unused", Mode: filemode.Dir, Hash: otherTree},
	})
	updated := storeCommit(t, source, updatedRoot, "updated main")
	if err := source.Storer.SetReference(plumbing.NewHashReference(plumbing.NewBranchReferenceName("main"), updated)); err != nil {
		t.Fatal(err)
	}
	if err := checkout.Fetch(context.Background(), "main", nil); err != nil {
		t.Fatalf("filtered fetch after main moves: %v", err)
	}
	if err := checkout.(*nativeRepository).HydrateSelected(context.Background(), updated, []string{"chosen"}, nil); err != nil {
		t.Fatalf("hydrate updated selected blob: %v", err)
	}
	if err := checkout.(*nativeRepository).repository.Storer.HasEncodedObject(otherBlob); err == nil {
		t.Fatal("unselected blob was transferred during updated fetch")
	}
	if err := checkout.Materialize(updated, []string{"chosen"}); err != nil {
		t.Fatalf("materialize updated tree: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(checkoutDirectory, "chosen", "mcp.yaml")); err != nil || string(data) != "updated selected content" {
		t.Fatalf("updated selected content = %q, %v", data, err)
	}
	// A server can advertise filtering yet refuse direct blob wants. The
	// checkout must still be usable after a full pack fallback.
	if output, err := exec.Command(gitPath, "-C", sourceDirectory, "config", "uploadpack.allowReachableSHA1InWant", "false").CombinedOutput(); err != nil {
		t.Fatalf("disable reachable object wants: %v: %s", err, output)
	}
	fallbackBlob := storeBlob(t, source, "fallback content")
	fallbackTree := storeTree(t, source, []object.TreeEntry{{Name: "mcp.yaml", Mode: filemode.Regular, Hash: fallbackBlob}})
	fallbackRoot := storeTree(t, source, []object.TreeEntry{
		{Name: "chosen", Mode: filemode.Dir, Hash: fallbackTree},
		{Name: "unused", Mode: filemode.Dir, Hash: otherTree},
	})
	fallbackCommit := storeCommit(t, source, fallbackRoot, "fallback main")
	if err := source.Storer.SetReference(plumbing.NewHashReference(plumbing.NewBranchReferenceName("main"), fallbackCommit)); err != nil {
		t.Fatal(err)
	}
	if err := checkout.Fetch(context.Background(), "main", nil); err != nil {
		t.Fatalf("filtered fetch before fallback: %v", err)
	}
	if err := checkout.(*nativeRepository).HydrateSelected(context.Background(), fallbackCommit, []string{"chosen"}, nil); err != nil {
		t.Fatalf("hydrate with full-pack fallback: %v", err)
	}
	if err := checkout.(*nativeRepository).repository.Storer.HasEncodedObject(otherBlob); err != nil {
		t.Fatalf("full-pack fallback did not transfer the other blob: %v", err)
	}
	if err := checkout.Materialize(fallbackCommit, []string{"chosen"}); err != nil {
		t.Fatalf("materialize fallback tree: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(checkoutDirectory, "chosen", "mcp.yaml")); err != nil || string(data) != "fallback content" {
		t.Fatalf("fallback selected content = %q, %v", data, err)
	}
}

func TestNetworkCloneResolvesSelectedTag(t *testing.T) {
	_, sourceDirectory, main, _ := newBareSource(t)
	remoteURL := gitDaemon(t, sourceDirectory)
	checkout, err := (Native{}).Clone(context.Background(), remoteURL, filepath.Join(t.TempDir(), "checkout"), "v1", nil)
	if err != nil {
		t.Fatalf("clone selected tag: %v", err)
	}
	if err := checkout.Fetch(context.Background(), "v1", nil); err != nil {
		t.Fatalf("fetch selected tag: %v", err)
	}
	if got, err := checkout.Resolve("refs/tags/v1"); err != nil || got != main {
		t.Fatalf("tag = %s, %v; want %s", got, err, main)
	}
}

func TestCloneFallsBackWhenShallowIsUnsupported(t *testing.T) {
	source, _, main, _ := newBareSource(t)
	remoteURL := "test://catalog.example/no-shallow"
	client.InstallProtocol("test", server.NewServer(server.MapLoader{remoteURL: source.Storer}))
	t.Cleanup(func() { client.InstallProtocol("test", nil) })
	checkout, err := (Native{}).Clone(context.Background(), remoteURL, filepath.Join(t.TempDir(), "checkout"), "main", nil)
	if err != nil {
		t.Fatalf("clone with shallow fallback: %v", err)
	}
	if err := checkout.Fetch(context.Background(), "main", nil); err != nil {
		t.Fatalf("fetch selected main: %v", err)
	}
	if got, err := checkout.Resolve("refs/remotes/origin/main"); err != nil || got != main {
		t.Fatalf("main = %s, %v; want %s", got, err, main)
	}
	if _, err := checkout.Resolve("refs/remotes/origin/feature"); err == nil {
		t.Fatal("unselected feature branch was fetched")
	}
	selectedCheckout, err := (Native{}).CloneSelected(context.Background(), remoteURL, filepath.Join(t.TempDir(), "selected"), "main", []string{"chosen"}, nil)
	if err != nil {
		t.Fatalf("clone without filter support: %v", err)
	}
	if selectedCheckout.(*nativeRepository).isPartial() {
		t.Fatal("checkout was marked partial without server filter support")
	}
}

func TestFileURLMatchesItsLocalCheckoutOrigin(t *testing.T) {
	directory := t.TempDir()
	path := filepath.ToSlash(directory)
	if runtime.GOOS == "windows" {
		path = "/" + path
	}
	fileURL := (&url.URL{Scheme: "file", Path: path}).String()
	if !SameRemoteURL(directory, fileURL) {
		t.Fatalf("local checkout origin %q does not match %q", directory, fileURL)
	}
}

func gitDaemon(t *testing.T, repositoryDirectory string) string {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is required for the shallow transport integration test")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	command := exec.Command(gitPath, "daemon", "--reuseaddr", "--export-all", "--listen=127.0.0.1",
		fmt.Sprintf("--port=%d", port), "--base-path="+filepath.Dir(repositoryDirectory))
	if err := command.Start(); err != nil {
		t.Fatalf("start git daemon: %v", err)
	}
	t.Cleanup(func() {
		_ = command.Process.Kill()
		_ = command.Wait()
	})
	remoteURL := fmt.Sprintf("git://127.0.0.1:%d/%s", port, filepath.Base(repositoryDirectory))
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		_, err := remoteReference(ctx, remoteURL, "main", nil)
		cancel()
		if err == nil {
			return remoteURL
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("git daemon did not start for %s", remoteURL)
	return ""
}

// referenceNames lists the target's references, so a test can tell "the ref is
// gone" from "the ref exists but does not resolve".
func referenceNames(t *testing.T, directory string) map[plumbing.ReferenceName]plumbing.Hash {
	t.Helper()
	repository, err := git.PlainOpen(directory)
	if err != nil {
		t.Fatalf("open the checkout: %v", err)
	}
	references, err := repository.References()
	if err != nil {
		t.Fatalf("list references: %v", err)
	}
	defer references.Close()
	names := map[plumbing.ReferenceName]plumbing.Hash{}
	if err := references.ForEach(func(reference *plumbing.Reference) error {
		if reference.Type() == plumbing.HashReference {
			names[reference.Name()] = reference.Hash()
		}
		return nil
	}); err != nil {
		t.Fatalf("iterate references: %v", err)
	}
	return names
}

// TestLocalFetchPrunesADeletedBranchAndTag is the defect: mirrorLocalRefs only
// ever created or overwrote refs, so for a bare local path or file:// remote a
// branch deleted upstream kept its refs/remotes/origin/<branch> forever and
// resolveCommit kept succeeding against a commit that no longer existed.
//
// `git fetch --prune` was the CLI behaviour this replaces.
func TestLocalFetchPrunesADeletedBranchAndTag(t *testing.T) {
	source, sourceDirectory, main, feature := newBareSource(t)
	checkoutDirectory := filepath.Join(t.TempDir(), "checkout")

	checkout, err := cloneLocal(sourceDirectory, checkoutDirectory)
	if err != nil {
		t.Fatalf("cloneLocal: %v", err)
	}
	for revision, want := range map[string]plumbing.Hash{
		"refs/remotes/origin/main":    main,
		"refs/remotes/origin/feature": feature,
		"refs/tags/v1":                main,
	} {
		got, err := checkout.Resolve(revision)
		if err != nil || got != want {
			t.Fatalf("Resolve(%q) = (%s, %v), want %s", revision, got, err, want)
		}
	}

	// The upstream branch and tag disappear.
	for _, name := range []plumbing.ReferenceName{
		plumbing.NewBranchReferenceName("feature"),
		plumbing.NewTagReferenceName("v1"),
	} {
		if err := source.Storer.RemoveReference(name); err != nil {
			t.Fatalf("remove %s from the source: %v", name, err)
		}
	}

	if err := checkout.Fetch(context.Background(), "main", nil); err != nil {
		t.Fatalf("Fetch after the upstream deletion: %v", err)
	}

	if hash, err := checkout.Resolve("refs/remotes/origin/feature"); err == nil {
		t.Fatalf("the deleted branch still resolves to %s", hash)
	}
	if hash, err := checkout.Resolve("refs/tags/v1"); err == nil {
		t.Fatalf("the deleted tag still resolves to %s", hash)
	}

	// The refs are gone, not merely unresolvable.
	names := referenceNames(t, checkoutDirectory)
	if hash, present := names["refs/remotes/origin/feature"]; present {
		t.Errorf("refs/remotes/origin/feature survived the prune (%s)", hash)
	}
	if hash, present := names["refs/tags/v1"]; present {
		t.Errorf("refs/tags/v1 survived the prune (%s)", hash)
	}

	// The branch the source still carries is untouched.
	if got, err := checkout.Resolve("refs/remotes/origin/main"); err != nil || got != main {
		t.Fatalf("Resolve(main) = (%s, %v), want %s", got, err, main)
	}
	if hash, present := names["refs/remotes/origin/main"]; !present || hash != main {
		t.Errorf("refs/remotes/origin/main = (%s, %v), want it kept", hash, present)
	}
}

// TestLocalFetchMovesABranchToANewCommit covers the other half of the mirror:
// the prune must not drop a ref whose source moved (a rewritten upstream branch
// is forced, like `git fetch` does).
func TestLocalFetchMovesABranchToANewCommit(t *testing.T) {
	source, sourceDirectory, main, _ := newBareSource(t)
	checkoutDirectory := filepath.Join(t.TempDir(), "checkout")
	checkout, err := cloneLocal(sourceDirectory, checkoutDirectory)
	if err != nil {
		t.Fatalf("cloneLocal: %v", err)
	}

	// A rewritten main: the same ref name at a different commit.
	rewritten := storeCommit(t, source, storeTree(t, source, []object.TreeEntry{}), "rewritten main")
	if err := source.Storer.SetReference(plumbing.NewHashReference(plumbing.NewBranchReferenceName("main"), rewritten)); err != nil {
		t.Fatalf("move main: %v", err)
	}
	if err := checkout.Fetch(context.Background(), "main", nil); err != nil {
		t.Fatalf("Fetch after the rewrite: %v", err)
	}
	if got, err := checkout.Resolve("refs/remotes/origin/main"); err != nil || got != rewritten {
		t.Fatalf("Resolve(main) = (%s, %v), want the rewritten commit %s (was %s)", got, err, rewritten, main)
	}
}
