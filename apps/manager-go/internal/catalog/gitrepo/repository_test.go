package gitrepo

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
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

	if err := checkout.Fetch(context.Background(), nil); err != nil {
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
	if err := checkout.Fetch(context.Background(), nil); err != nil {
		t.Fatalf("Fetch after the rewrite: %v", err)
	}
	if got, err := checkout.Resolve("refs/remotes/origin/main"); err != nil || got != rewritten {
		t.Fatalf("Resolve(main) = (%s, %v), want the rewritten commit %s (was %s)", got, err, rewritten, main)
	}
}
