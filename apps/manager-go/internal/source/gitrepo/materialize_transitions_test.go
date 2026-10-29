package gitrepo

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func TestMaterializeReplacesEntryTypesBeforeTraversing(t *testing.T) {
	for _, tc := range []struct {
		name          string
		before, after filemode.FileMode
	}{
		{"symlink to directory", filemode.Symlink, filemode.Dir},
		{"file to directory", filemode.Regular, filemode.Dir},
		{"symlink to submodule", filemode.Symlink, filemode.Submodule},
		{"file to submodule", filemode.Regular, filemode.Submodule},
		{"directory to symlink", filemode.Dir, filemode.Symlink},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repository, directory := newFixtureRepository(t)
			outside := t.TempDir()
			sentinel := filepath.Join(outside, "payload.txt")
			if err := os.WriteFile(sentinel, []byte("outside must remain untouched"), 0o644); err != nil {
				t.Fatal(err)
			}
			file := storeBlob(t, repository, "repository content")
			subtree := storeTree(t, repository, []object.TreeEntry{{Name: "payload.txt", Mode: filemode.Regular, Hash: file}})
			hashFor := func(mode filemode.FileMode) plumbing.Hash {
				switch mode {
				case filemode.Dir:
					return subtree
				case filemode.Symlink:
					return storeBlob(t, repository, outside)
				case filemode.Submodule:
					return storeCommit(t, repository, storeTree(t, repository, nil), "submodule")
				default:
					return file
				}
			}
			view := &nativeRepository{repository: repository, directory: directory}
			for _, mode := range []filemode.FileMode{tc.before, tc.after} {
				commit := storeCommit(t, repository, storeTree(t, repository, []object.TreeEntry{{Name: "entry", Mode: mode, Hash: hashFor(mode)}}), mode.String())
				if err := view.materialize(commit, nil); err != nil {
					t.Fatalf("materialize %s: %v", mode, err)
				}
			}
			content, err := os.ReadFile(sentinel)
			if err != nil || string(content) != "outside must remain untouched" {
				t.Fatalf("materialize wrote through the previous symlink: %q, %v", content, err)
			}
			info, err := os.Lstat(filepath.Join(directory, "entry"))
			if err != nil {
				t.Fatal(err)
			}
			if tc.after == filemode.Symlink {
				if info.Mode()&os.ModeSymlink == 0 {
					t.Fatalf("entry has mode %s, want symlink", info.Mode())
				}
			} else if !info.IsDir() {
				t.Fatalf("entry has mode %s, want directory", info.Mode())
			}
			if tc.after == filemode.Dir {
				content, err := os.ReadFile(filepath.Join(directory, "entry", "payload.txt"))
				if err != nil || string(content) != "repository content" {
					t.Fatalf("materialized directory content = %q, %v", content, err)
				}
			}
		})
	}
}

func TestMaterializeRejectsUnsafeTreeEntryNames(t *testing.T) {
	for _, name := range []string{"../outside.txt", ".git"} {
		t.Run(name, func(t *testing.T) {
			repository, directory := newFixtureRepository(t)
			outside := filepath.Join(filepath.Dir(directory), "outside.txt")
			if err := os.WriteFile(outside, []byte("untouched"), 0o644); err != nil {
				t.Fatal(err)
			}
			file := storeBlob(t, repository, "untrusted content")
			entry := object.TreeEntry{Name: name, Mode: filemode.Regular, Hash: file}
			if name == ".git" {
				entry.Mode = filemode.Dir
				entry.Hash = storeTree(t, repository, []object.TreeEntry{{Name: "unexpected", Mode: filemode.Regular, Hash: file}})
			}
			commit := storeCommit(t, repository, storeTree(t, repository, []object.TreeEntry{entry}), "unsafe entry")
			if err := writeTree(repository, commit, directory, nil, false); err == nil {
				t.Fatal("materialization accepted an entry outside its worktree namespace")
			}
			if _, err := os.Stat(filepath.Join(directory, ".git", "unexpected")); !os.IsNotExist(err) {
				t.Fatalf("Git metadata was modified: %v", err)
			}
			if content, err := os.ReadFile(outside); err != nil || string(content) != "untouched" {
				t.Fatalf("entry escaped the worktree: %q, %v", content, err)
			}
		})
	}
}
