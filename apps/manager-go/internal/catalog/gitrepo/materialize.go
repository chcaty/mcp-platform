package gitrepo

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// materializedMarker records the commit and selection the worktree currently
// holds.
//
// It lives beside the object store rather than in it: it describes this
// checkout's worktree, not the repository's content. Without it every sync would
// rewrite a whole worktree to reach the state it is already in.
//
// The selection is part of the key, not just the commit: turning mcpSelection on
// or off changes what the worktree must contain while the commit stays the same,
// and a marker keyed on the commit alone would leave the previous selection in
// place.
const materializedMarker = "mcp-materialized"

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

// writeTree walks a commit's tree into target.
//
// When prune is set, anything in target that the tree does not describe is
// removed afterwards, so the directory ends up an exact image rather than an
// accumulation of earlier syncs.
func writeTree(repository *git.Repository, commit plumbing.Hash, target string, selection []string, prune bool) error {
	commitObject, err := repository.CommitObject(commit)
	if err != nil {
		return fmt.Errorf("resolve commit %s: %w", commit, err)
	}
	tree, err := commitObject.Tree()
	if err != nil {
		return fmt.Errorf("read tree at %s: %w", commit, err)
	}

	written := map[string]bool{}
	var allowed map[string]bool
	if len(selection) > 0 {
		// Only a real selection filters. An empty map would mean "allow
		// nothing", which is the opposite of "no selection" — and silently
		// materialising an empty worktree is the worst way to find that out.
		allowed = map[string]bool{}
		for _, name := range selection {
			allowed[name] = true
		}
	}
	if err := writeSubtree(repository, tree, target, target, allowed, written); err != nil {
		return err
	}
	if !prune {
		return nil
	}
	return pruneWorktree(target, written)
}

// writeSubtree writes one tree level and recurses into the directories the
// selection allows. Only the root level is filtered: once inside a selected
// directory, everything below it belongs to the checkout.
func writeSubtree(repository *git.Repository, tree *object.Tree, target, root string, allowed map[string]bool, written map[string]bool) error {
	for _, entry := range tree.Entries {
		path := filepath.Join(target, entry.Name)
		switch entry.Mode {
		case filemode.Dir:
			if allowed != nil && !allowed[entry.Name] {
				continue
			}
			child, err := repository.TreeObject(entry.Hash)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
			if err := writeSubtree(repository, child, path, root, nil, written); err != nil {
				return err
			}
		case filemode.Submodule:
			// A submodule is a commit pointer, not content. An empty directory
			// keeps the layout without inventing a nested checkout nothing can
			// perform — and it is recorded as written, or
			// removeEmptyDirectories would delete it again in this same pass and
			// the layout this comment promises would not survive. `git checkout`
			// leaves the directory in place too.
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
			written[relativePath(root, path)] = true
		case filemode.Symlink:
			if err := writeSymlink(repository, entry, path); err != nil {
				return err
			}
			written[relativePath(root, path)] = true
		default:
			if err := writeBlob(repository, entry, path); err != nil {
				return err
			}
			written[relativePath(root, path)] = true
		}
	}
	return nil
}

// writeSymlink materialises a symlink entry, leaving an identical one alone.
func writeSymlink(repository *git.Repository, entry object.TreeEntry, path string) error {
	blob, err := repository.BlobObject(entry.Hash)
	if err != nil {
		return err
	}
	link, err := readBlob(blob)
	if err != nil {
		return err
	}
	if existing, err := os.Readlink(path); err == nil && existing == string(link) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Symlink(string(link), path)
}

// writeBlob materialises a file entry, leaving an identical one alone.
func writeBlob(repository *git.Repository, entry object.TreeEntry, path string) error {
	blob, err := repository.BlobObject(entry.Hash)
	if err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if entry.Mode == filemode.Executable {
		mode = 0o755
	}
	// A file whose content already matches is left untouched: a sync that only
	// adds a few files should not rewrite the rest of a large checkout, and an
	// untouched file keeps its mtime, which is what incremental build caches
	// downstream look at.
	if matches, err := fileMatches(path, blob); err == nil && matches {
		return ensureMode(path, mode)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// A destination that is not a regular file has to go before the open, the way
	// writeSymlink does it. Opening an existing symlink with O_TRUNC follows it
	// and truncates the *target* — which can live outside the checkout — and
	// opening a directory fails with EISDIR and would abort the whole sync.
	// `git checkout` replaces the entry instead of writing through it, so this
	// does too; a directory goes as a whole because a plain remove refuses to drop
	// a non-empty one, and the worktree is an image of the tree (the old sequence
	// got the same result with `git clean -fdx` before the checkout).
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		if info.IsDir() {
			if err := os.RemoveAll(path); err != nil {
				return err
			}
		} else if err := os.Remove(path); err != nil {
			return err
		}
	}
	reader, err := blob.Reader()
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(file, reader); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return ensureMode(path, mode)
}

// fileMatches reports whether path already holds exactly this blob.
func fileMatches(path string, blob *object.Blob) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	// A symlink where a file belongs (or the reverse) never matches.
	if !info.Mode().IsRegular() || info.Size() != blob.Size {
		return false, nil
	}
	existing, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	content, err := readBlob(blob)
	if err != nil {
		return false, err
	}
	return bytes.Equal(existing, content), nil
}

// ensureMode applies an entry's permission bits when they drifted.
func ensureMode(path string, mode os.FileMode) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Mode().Perm() == mode.Perm() {
		return nil
	}
	return os.Chmod(path, mode)
}

// readBlob returns a blob's content.
func readBlob(blob *object.Blob) ([]byte, error) {
	reader, err := blob.Reader()
	if err != nil {
		return nil, err
	}
	defer func() { _ = reader.Close() }()
	return io.ReadAll(reader)
}

// relativePath returns path relative to root, with the separators a marker file
// can carry across platforms.
func relativePath(root, path string) string {
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(relative)
}

// pruneWorktree removes everything under root that the tree did not produce,
// then the directories left empty. `.git` is never touched: it is the
// repository, not the checkout.
func pruneWorktree(root string, written map[string]bool) error {
	var removals []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		relative := relativePath(root, path)
		if relative == ".git" || strings.HasPrefix(relative, ".git/") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() || written[relative] {
			return nil
		}
		removals = append(removals, path)
		return nil
	})
	if err != nil {
		return err
	}
	var failures []error
	for _, path := range removals {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failures = append(failures, err)
		}
	}
	if err := removeEmptyDirectories(root, written); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

// removeEmptyDirectories removes directories left empty, deepest first.
//
// The empty directories an unselected top-level directory leaves behind would
// otherwise accumulate, and a build context full of empty directories is not
// what the tree describes. A directory the tree itself describes — the empty
// directory a submodule entry materialises as — is in written and is kept.
func removeEmptyDirectories(root string, written map[string]bool) error {
	var directories []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		relative := relativePath(root, path)
		if relative == ".git" || strings.HasPrefix(relative, ".git/") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() && !written[relative] {
			directories = append(directories, path)
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Deepest first, so a parent emptied by its children is removed too.
	slices.SortFunc(directories, func(a, b string) int { return len(b) - len(a) })
	var failures []error
	for _, directory := range directories {
		entries, err := os.ReadDir(directory)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			failures = append(failures, err)
			continue
		}
		if len(entries) > 0 {
			continue
		}
		if err := os.Remove(directory); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// markerPath is where a checkout records the commit its worktree holds.
func markerPath(directory string) string {
	return filepath.Join(directory, ".git", materializedMarker)
}

// readMarker returns the commit the worktree was last materialised at.
func readMarker(directory string) (string, error) {
	data, err := os.ReadFile(markerPath(directory))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

// writeMarker records the worktree state the checkout now holds.
func writeMarker(directory, state string) error {
	return os.WriteFile(markerPath(directory), []byte(state+"\n"), 0o644)
}
