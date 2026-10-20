package gitrepo

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

// ExportTree writes the content of one commit into target as plain files.
//
// It is what a build's source snapshot is made of, and it replaces
// `git clone --no-hardlinks --no-checkout` followed by `git checkout --detach`:
//
//   - Files come out of the repository's *object database*, keyed by commit, so
//     a catalog sync that moves the checkout's HEAD while a build is running
//     cannot change what is being built. The old clone bought that by copying
//     the whole object database aside; reading the commit directly needs no copy.
//   - No `.git` directory is produced. The build context is the source tree, and
//     shipping VCS metadata and the checkout's own state into an image is not
//     something a build should do by accident.
//   - A sparse catalog checkout still works: the selected tree is read from the
//     object database at the pinned commit, even after a later sync moves HEAD.
func ExportTree(directory, commit, target string) error {
	return ExportTreeSelected(directory, commit, target, nil)
}

// ExportTreeSelected writes the selected top-level directories and root files
// from a pinned commit. A partial checkout may not have blobs from other paths.
func ExportTreeSelected(directory, commit, target string, selection []string) error {
	repository, err := git.PlainOpen(directory)
	if err != nil {
		return fmt.Errorf("open build source %s: %w", directory, err)
	}
	hash := plumbing.NewHash(strings.TrimSpace(commit))
	if hash.IsZero() {
		return fmt.Errorf("build source commit %q is not a hash", commit)
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	return writeTree(repository, hash, target, selection, false)
}

// materialize makes the checkout's worktree an image of commit.
//
//   - selection empty: a full checkout.
//   - selection non-empty: cone-mode sparse checkout — every root-level file is
//     always written, and only the selected top-level directories are descended
//     into. That is what `git sparse-checkout set --cone <dirs>` does, and the
//     root files matter: a repository's own mcp.yaml lives at the root, and a
//     sparse checkout that dropped it would make the catalog scan it blind.
//
// go-git's own sparse support (`CheckoutOptions.SparseCheckoutDirectories`) is
// deliberately not used: it filters the index with a plain string prefix, so it
// drops root files and mistakes `foo` for a prefix of `foobar`.
func (r *nativeRepository) materialize(commit plumbing.Hash, selection []string) error {
	// The marker is a full description of the desired worktree, so comparing it
	// is enough to know there is nothing to do.
	state := markerState(commit, selection)
	if current, err := readMarker(r.directory); err == nil && current == state {
		// The worktree already holds this commit and selection. Re-writing it
		// would only cost I/O; a checkout is only ever inspected, never edited in
		// place.
		return nil
	}
	if err := writeTree(r.repository, commit, r.directory, selection, true); err != nil {
		return err
	}
	return writeMarker(r.directory, state)
}

// markerState renders the worktree a commit and selection describe.
//
// The selection is sorted first so the same set always renders the same marker:
// the order it arrives in is the operator's, and a reordered list is not a
// different worktree.
func markerState(commit plumbing.Hash, selection []string) string {
	directories := append([]string(nil), selection...)
	slices.Sort(directories)
	return commit.String() + "\n" + strings.Join(directories, "\n")
}
