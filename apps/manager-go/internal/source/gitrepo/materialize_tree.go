package gitrepo

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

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
		// A decoded object is not necessarily a valid Git worktree. Entry names
		// are single components, and Git metadata is never repository content.
		if entry.Name == "." || !filepath.IsLocal(entry.Name) || filepath.Base(entry.Name) != entry.Name || strings.EqualFold(entry.Name, ".git") {
			return fmt.Errorf("invalid Git tree entry %q", entry.Name)
		}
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
			if err := prepareDirectory(path); err != nil {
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
			if err := prepareDirectory(path); err != nil {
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

// prepareDirectory replaces an old file or symlink before descending into a
// tree. MkdirAll alone follows a symlink, potentially writing outside checkout.
func prepareDirectory(path string) error {
	if info, err := os.Lstat(path); err == nil {
		if !info.IsDir() {
			if err := os.Remove(path); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.MkdirAll(path, 0o755)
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
	// RemoveAll removes a directory entry without following a symlink, and also
	// handles a non-empty tree that this commit replaces with a link.
	if err := os.RemoveAll(path); err != nil {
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
