package gitrepo

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// --- fixtures -------------------------------------------------------------
//
// The fixtures are built with go-git's object API rather than the `git` binary:
// the transitions under test (a symlink replaced by a regular file, a directory
// replaced by a file, a gitlink entry) are exactly the ones a worktree-based
// fixture is worst at, and this way the tests need no CLI.

// newFixtureRepository initialises a non-bare repository whose worktree is the
// directory materialize writes into.
func newFixtureRepository(t *testing.T) (*git.Repository, string) {
	t.Helper()
	directory := t.TempDir()
	repository, err := git.PlainInit(directory, false)
	if err != nil {
		t.Fatalf("init repository: %v", err)
	}
	return repository, directory
}

// storeBlob writes content into the object database and returns its hash.
func storeBlob(t *testing.T, repository *git.Repository, content string) plumbing.Hash {
	t.Helper()
	encoded := repository.Storer.NewEncodedObject()
	encoded.SetType(plumbing.BlobObject)
	writer, err := encoded.Writer()
	if err != nil {
		t.Fatalf("blob writer: %v", err)
	}
	if _, err := writer.Write([]byte(content)); err != nil {
		t.Fatalf("write blob: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close blob: %v", err)
	}
	hash, err := repository.Storer.SetEncodedObject(encoded)
	if err != nil {
		t.Fatalf("store blob: %v", err)
	}
	return hash
}

// storeTree writes a tree into the object database and returns its hash.
func storeTree(t *testing.T, repository *git.Repository, entries []object.TreeEntry) plumbing.Hash {
	t.Helper()
	sort.Sort(object.TreeEntrySorter(entries))
	tree := &object.Tree{Entries: entries}
	encoded := repository.Storer.NewEncodedObject()
	if err := tree.Encode(encoded); err != nil {
		t.Fatalf("encode tree: %v", err)
	}
	hash, err := repository.Storer.SetEncodedObject(encoded)
	if err != nil {
		t.Fatalf("store tree: %v", err)
	}
	return hash
}

// storeCommit writes a commit for a tree into the object database.
func storeCommit(t *testing.T, repository *git.Repository, tree plumbing.Hash, message string) plumbing.Hash {
	t.Helper()
	when := time.Unix(1700000000, 0).UTC()
	signature := object.Signature{Name: "Catalog Test", Email: "catalog@example.com", When: when}
	commit := &object.Commit{Author: signature, Committer: signature, Message: message, TreeHash: tree}
	encoded := repository.Storer.NewEncodedObject()
	if err := commit.Encode(encoded); err != nil {
		t.Fatalf("encode commit: %v", err)
	}
	hash, err := repository.Storer.SetEncodedObject(encoded)
	if err != nil {
		t.Fatalf("store commit: %v", err)
	}
	return hash
}

// --- submodule layout -----------------------------------------------------

// TestMaterializeKeepsTheEmptyDirectoryASubmoduleDescribes pins the layout a
// submodule entry produces.
//
// The directory was created and then deleted in the same pass — written only
// recorded files and symlinks, so removeEmptyDirectories removed it again — which
// is the opposite of what the code's own comment promised and of what
// `git checkout` leaves behind.
func TestMaterializeKeepsTheEmptyDirectoryASubmoduleDescribes(t *testing.T) {
	repository, directory := newFixtureRepository(t)
	readme := storeBlob(t, repository, "# monorepo\n")
	// A submodule entry is a commit pointer; the nested repository is never
	// materialised, so any commit hash stands in for it.
	pointer := storeCommit(t, repository, storeTree(t, repository, nil), "submodule tip")
	commit := storeCommit(t, repository, storeTree(t, repository, []object.TreeEntry{
		{Name: "README.md", Mode: filemode.Regular, Hash: readme},
		{Name: "vendor-lib", Mode: filemode.Submodule, Hash: pointer},
	}), "submodule layout")

	repositoryView := &nativeRepository{repository: repository, directory: directory}
	if err := repositoryView.materialize(commit, nil); err != nil {
		t.Fatalf("materialize: %v", err)
	}

	info, err := os.Stat(filepath.Join(directory, "vendor-lib"))
	if err != nil {
		t.Fatalf("the submodule directory was pruned: %v", err)
	}
	if !info.IsDir() {
		t.Fatalf("vendor-lib mode = %v, want a directory", info.Mode())
	}
	content, err := os.ReadFile(filepath.Join(directory, "README.md"))
	if err != nil || string(content) != "# monorepo\n" {
		t.Fatalf("README.md = %q (%v), want the file next to the submodule", content, err)
	}
}

// TestPruneWorktreeKeepsADescribedEmptyDirectoryAndDropsTheRest pins both halves
// of the prune contract: an empty directory the tree describes survives, and
// everything else — an empty directory, a stale file — is removed.
func TestPruneWorktreeKeepsADescribedEmptyDirectoryAndDropsTheRest(t *testing.T) {
	root := t.TempDir()
	described := filepath.Join(root, "vendor-lib")
	stale := filepath.Join(root, "stale-empty")
	for _, path := range []string{described, stale} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", path, err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("kept\n"), 0o644); err != nil {
		t.Fatalf("write README.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "stale.txt"), []byte("removed\n"), 0o644); err != nil {
		t.Fatalf("write stale.txt: %v", err)
	}

	written := map[string]bool{"README.md": true, "vendor-lib": true}
	if err := pruneWorktree(root, written); err != nil {
		t.Fatalf("pruneWorktree: %v", err)
	}

	if info, err := os.Stat(described); err != nil || !info.IsDir() {
		t.Fatalf("the described empty directory was pruned: %v", err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("an undescribed empty directory survived: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "stale.txt")); !os.IsNotExist(err) {
		t.Fatalf("an undescribed file survived: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "README.md")); err != nil {
		t.Fatalf("a described file was pruned: %v", err)
	}
}

// --- entry type transitions ----------------------------------------------

// TestMaterializeReplacesASymlinkWithoutWritingThroughIt pins the symlink →
// regular-file transition.
//
// writeBlob opened the destination with O_CREATE|O_WRONLY|O_TRUNC without
// removing an existing non-regular entry first, so the open followed the symlink
// and truncated its target — a path that can live outside the checkout. `git
// checkout` replaces the entry; so does the write now.
func TestMaterializeReplacesASymlinkWithoutWritingThroughIt(t *testing.T) {
	repository, directory := newFixtureRepository(t)
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("do not truncate me\n"), 0o644); err != nil {
		t.Fatalf("write the symlink target: %v", err)
	}

	link := storeBlob(t, repository, outside)
	first := storeCommit(t, repository, storeTree(t, repository, []object.TreeEntry{
		{Name: "entry", Mode: filemode.Symlink, Hash: link},
	}), "symlink")
	repositoryView := &nativeRepository{repository: repository, directory: directory}
	if err := repositoryView.materialize(first, nil); err != nil {
		t.Fatalf("materialize the symlink: %v", err)
	}
	if target, err := os.Readlink(filepath.Join(directory, "entry")); err != nil || target != outside {
		t.Fatalf("entry = (%q, %v), want a symlink to %q", target, err, outside)
	}

	file := storeBlob(t, repository, "now a regular file\n")
	second := storeCommit(t, repository, storeTree(t, repository, []object.TreeEntry{
		{Name: "entry", Mode: filemode.Regular, Hash: file},
	}), "regular file")
	if err := repositoryView.materialize(second, nil); err != nil {
		t.Fatalf("materialize over a symlink: %v", err)
	}

	info, err := os.Lstat(filepath.Join(directory, "entry"))
	if err != nil {
		t.Fatalf("lstat entry: %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("entry mode = %v, want a regular file", info.Mode())
	}
	content, err := os.ReadFile(filepath.Join(directory, "entry"))
	if err != nil || string(content) != "now a regular file\n" {
		t.Fatalf("entry = %q (%v), want the tree's content", content, err)
	}
	target, err := os.ReadFile(outside)
	if err != nil || string(target) != "do not truncate me\n" {
		t.Fatalf("the symlink target = %q (%v), want it untouched", target, err)
	}
}

// TestMaterializeReplacesADirectoryWithAFile pins the directory → file
// transition, including the non-empty directory a plain remove cannot drop.
//
// The old open failed with EISDIR and reported the whole sync as failed; the fix
// removes the entry first, as writeSymlink already did.
func TestMaterializeReplacesADirectoryWithAFile(t *testing.T) {
	repository, directory := newFixtureRepository(t)
	inner := storeBlob(t, repository, "inner\n")
	subtree := storeTree(t, repository, []object.TreeEntry{
		{Name: "a.txt", Mode: filemode.Regular, Hash: inner},
	})
	first := storeCommit(t, repository, storeTree(t, repository, []object.TreeEntry{
		{Name: "conf", Mode: filemode.Dir, Hash: subtree},
	}), "directory")
	repositoryView := &nativeRepository{repository: repository, directory: directory}
	if err := repositoryView.materialize(first, nil); err != nil {
		t.Fatalf("materialize the directory: %v", err)
	}

	// An untracked file makes the directory non-empty: os.Remove would fail with
	// ENOTEMPTY, and the worktree is an image of the tree, so it goes as a whole
	// (what `git clean -fdx` did before the checkout).
	if err := os.WriteFile(filepath.Join(directory, "conf", "untracked.txt"), []byte("untracked\n"), 0o644); err != nil {
		t.Fatalf("write the untracked file: %v", err)
	}

	file := storeBlob(t, repository, "now a file\n")
	second := storeCommit(t, repository, storeTree(t, repository, []object.TreeEntry{
		{Name: "conf", Mode: filemode.Regular, Hash: file},
	}), "file")
	if err := repositoryView.materialize(second, nil); err != nil {
		t.Fatalf("materialize over a directory: %v", err)
	}

	info, err := os.Lstat(filepath.Join(directory, "conf"))
	if err != nil {
		t.Fatalf("lstat conf: %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("conf mode = %v, want a regular file", info.Mode())
	}
	content, err := os.ReadFile(filepath.Join(directory, "conf"))
	if err != nil || string(content) != "now a file\n" {
		t.Fatalf("conf = %q (%v), want the tree's content", content, err)
	}
}

// TestMaterializeReplacesAFileWithASymlink pins the reverse transition, where the
// destination is a regular file: the symlink write must not fail with EEXIST.
func TestMaterializeReplacesAFileWithASymlink(t *testing.T) {
	repository, directory := newFixtureRepository(t)
	file := storeBlob(t, repository, "plain\n")
	first := storeCommit(t, repository, storeTree(t, repository, []object.TreeEntry{
		{Name: "entry", Mode: filemode.Regular, Hash: file},
	}), "regular file")
	repositoryView := &nativeRepository{repository: repository, directory: directory}
	if err := repositoryView.materialize(first, nil); err != nil {
		t.Fatalf("materialize the file: %v", err)
	}

	target := filepath.Join(directory, "real-target")
	link := storeBlob(t, repository, target)
	second := storeCommit(t, repository, storeTree(t, repository, []object.TreeEntry{
		{Name: "entry", Mode: filemode.Symlink, Hash: link},
	}), "symlink")
	if err := repositoryView.materialize(second, nil); err != nil {
		t.Fatalf("materialize over a file: %v", err)
	}

	if got, err := os.Readlink(filepath.Join(directory, "entry")); err != nil || got != target {
		t.Fatalf("entry = (%q, %v), want a symlink to %q", got, err, target)
	}
}
