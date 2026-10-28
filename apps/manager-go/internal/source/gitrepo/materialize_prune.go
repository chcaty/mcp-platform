package gitrepo

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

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
