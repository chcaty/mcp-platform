package gitrepo

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
)

// localSource reports whether a remote URL names a location on this filesystem,
// and returns the directory it points at.
func localSource(remoteURL string) (string, bool) {
	trimmed := strings.TrimSpace(remoteURL)
	if trimmed == "" {
		return "", false
	}
	if strings.HasPrefix(trimmed, "file://") {
		parsed, err := url.Parse(trimmed)
		if err != nil {
			return "", false
		}
		path := parsed.Path
		// file://host/path is only meaningful for an empty or localhost host.
		if parsed.Host != "" && parsed.Host != "localhost" {
			return "", false
		}
		if runtime.GOOS == "windows" && len(path) >= 3 && path[0] == '/' && path[2] == ':' {
			path = path[1:]
		}
		return filepath.FromSlash(path), true
	}
	// A bare path is a local source too; repository_spec.go accepts ./x, /x and ~x.
	if endpoint, err := transport.NewEndpoint(trimmed); err == nil && endpoint.Protocol == "file" {
		return endpoint.Path, true
	}
	return "", false
}

// SameRemoteURL treats file:// and its equivalent local path as one remote.
func SameRemoteURL(left, right string) bool {
	leftPath, leftLocal := localSource(left)
	rightPath, rightLocal := localSource(right)
	if leftLocal && rightLocal {
		return filepath.Clean(leftPath) == filepath.Clean(rightPath)
	}
	return left == right
}

// localRemote reports whether an existing checkout was cloned from a local
// source, by looking at where its origin points.
func localRemote(directory string) string {
	repository, err := git.PlainOpen(directory)
	if err != nil {
		return ""
	}
	remote, err := repository.Remote("origin")
	if err != nil {
		return ""
	}
	for _, url := range remote.Config().URLs {
		if source, ok := localSource(url); ok {
			return source
		}
	}
	return ""
}

// cloneLocal creates a checkout from a local source.
//
// A local Git clone is a copy of the object database plus the source's refs, so
// that is what this does: no transport, no `git-upload-pack`, and the resulting
// checkout is indistinguishable from a network clone as far as the catalog is
// concerned (branches under refs/remotes/origin/*, tags under refs/tags/*).
func cloneLocal(source, directory string) (Repository, error) {
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return nil, err
	}
	repository, err := git.PlainInit(directory, false)
	if err != nil {
		return nil, err
	}
	if err := syncLocal(repository, source); err != nil {
		return nil, err
	}
	// Record where it came from, so a later fetch can re-sync.
	if _, err := repository.CreateRemote(&config.RemoteConfig{Name: "origin", URLs: []string{source}}); err != nil &&
		!errors.Is(err, git.ErrRemoteExists) {
		return nil, err
	}
	return &nativeRepository{repository: repository, directory: directory, localSource: source}, nil
}

// syncLocal copies the source's objects and mirrors its refs into the checkout.
func syncLocal(target *git.Repository, source string) error {
	sourceRepository, err := git.PlainOpen(source)
	if err != nil {
		return fmt.Errorf("open local git source %s: %w", source, err)
	}
	if err := copyObjectStore(sourceRepository, target); err != nil {
		return err
	}
	return mirrorLocalRefs(sourceRepository, target)
}

// copyObjectStore copies every object the source holds into the target.
//
// Objects are immutable and content-addressed, so an object that already exists
// is left alone: a re-sync after the source gained commits only copies the new
// ones.
func copyObjectStore(source, target *git.Repository) error {
	iter, err := source.Storer.IterEncodedObjects(plumbing.AnyObject)
	if err != nil {
		return err
	}
	defer iter.Close()

	return iter.ForEach(func(object plumbing.EncodedObject) error {
		// HasEncodedObject returns nil when the object is already there, and an
		// object is immutable and content-addressed, so that is the whole
		// "already synced" test.
		if target.Storer.HasEncodedObject(object.Hash()) == nil {
			return nil
		}
		_, err := target.Storer.SetEncodedObject(object)
		return err
	})
}

// mirrorLocalRefs recreates the source's branches and tags in the target,
// branching them under refs/remotes/origin/* the way a network fetch does, and
// deletes the mirrored refs whose source no longer exists.
//
// The deletion half is what `git fetch --prune` did: without it a branch deleted
// upstream kept its refs/remotes/origin/<branch> in the checkout forever, so
// resolveCommit kept resolving the configured ref to a commit that no longer
// exists and the catalog kept scanning and building a stale revision.
func mirrorLocalRefs(source, target *git.Repository) error {
	// The source is read to completion before anything is written, so the refs
	// that must survive are known before the stale ones are removed.
	desired := map[plumbing.ReferenceName]plumbing.Hash{}
	references, err := source.References()
	if err != nil {
		return err
	}
	err = references.ForEach(func(reference *plumbing.Reference) error {
		if reference.Type() != plumbing.HashReference {
			return nil
		}
		name := reference.Name()
		switch {
		case name.IsBranch():
			short := strings.TrimPrefix(name.String(), "refs/heads/")
			desired[plumbing.NewRemoteReferenceName("origin", short)] = reference.Hash()
		case name.IsTag():
			desired[name] = reference.Hash()
		}
		return nil
	})
	references.Close()
	if err != nil {
		return err
	}

	var failures []error
	for name, hash := range desired {
		if err := target.Storer.SetReference(plumbing.NewHashReference(name, hash)); err != nil {
			failures = append(failures, err)
		}
	}
	if err := pruneLocalRefs(target, desired); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

// originRemotePrefix is where a local sync mirrors the source's branches, the
// same layout a network fetch produces.
const originRemotePrefix = "refs/remotes/origin/"

// pruneLocalRefs removes the mirrored refs the source no longer carries: every
// refs/remotes/origin/* branch and every tag. Only the refs a local sync owns are
// touched, and symbolic refs (a network clone's refs/remotes/origin/HEAD, which
// cloneLocal never creates) are left alone.
func pruneLocalRefs(target *git.Repository, desired map[plumbing.ReferenceName]plumbing.Hash) error {
	references, err := target.References()
	if err != nil {
		return err
	}
	defer references.Close()

	var stale []plumbing.ReferenceName
	err = references.ForEach(func(reference *plumbing.Reference) error {
		if reference.Type() != plumbing.HashReference {
			return nil
		}
		name := reference.Name()
		mirrored := strings.HasPrefix(name.String(), originRemotePrefix) || name.IsTag()
		if !mirrored {
			return nil
		}
		if _, ok := desired[name]; !ok {
			stale = append(stale, name)
		}
		return nil
	})
	if err != nil {
		return err
	}

	var failures []error
	for _, name := range stale {
		if err := target.Storer.RemoveReference(name); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
