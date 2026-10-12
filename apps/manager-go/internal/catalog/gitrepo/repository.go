// Package gitrepo owns the Git operations the catalog drives.
//
// It replaces the installed `git` binary the catalog used to shell out to
// (internal/catalog/gitcli). That process boundary was one of the three reasons
// the Manager image had to be a full Debian userland: `git` pulled in its own
// closure, and Git-over-SSH additionally needed an `openssh-client`. Everything
// here runs in process through go-git and golang.org/x/crypto/ssh, so the image
// ships no VCS binaries at all.
//
// The one thing go-git does not provide is a Go-native *local* transport: its
// `file://` client runs `git-upload-pack`. A local or `file://` remote — which
// repository_spec.go accepts — is therefore served by copying the source's
// object store and mirroring its refs, which is all a local Git clone is.
package gitrepo

import (
	"context"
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
	"github.com/go-git/go-git/v5/storage/memory"
)

// Repository is the catalog's view of one local checkout.
//
// It is an interface so the catalog keeps the injectable seam the process
// wrapper used to provide: a test can substitute an implementation without a
// network remote.
type Repository interface {
	// RemoteURL is the origin used by this checkout.
	RemoteURL() (string, error)
	// Fetch updates the remote-tracking refs and tags, pruning deleted remote
	// branches.
	Fetch(ctx context.Context, ref string, auth transport.AuthMethod) error
	// Resolve resolves a revision (ref, tag, or abbreviated hash) to a commit.
	Resolve(revision string) (plumbing.Hash, error)
	// Materialize makes the worktree an image of commit, forcing away local
	// modifications. When selection is non-empty it applies a cone-mode sparse
	// checkout: all root-level files, plus the selected top-level directories.
	Materialize(commit plumbing.Hash, selection []string) error
}

// Opener creates and opens checkouts.
type Opener interface {
	// IsRepository reports whether the directory already holds a checkout, which
	// is what decides between cloning and fetching.
	IsRepository(directory string) bool
	// Clone creates the checkout at directory without checking anything out.
	Clone(ctx context.Context, remoteURL, directory, ref string, auth transport.AuthMethod) (Repository, error)
	// Open opens an existing checkout.
	Open(directory string) (Repository, error)
}

// Native is the production Opener: real repositories on disk, driven by go-git.
type Native struct{}

// Interface assertion.
var _ Opener = Native{}

// IsRepository reports whether the directory holds a Git checkout.
//
// It replaces the old `isDirectory(directory/.git)` check, which could not see a
// worktree whose .git is a file, or a checkout recorded differently by a future
// go-git. It is part of the seam rather than a package function because the
// clone-or-open decision belongs to whichever implementation owns the checkouts.
func (Native) IsRepository(directory string) bool {
	_, err := git.PlainOpen(directory)
	return err == nil
}

// Clone creates a checkout of remoteURL at directory, without checking anything
// out: the catalog decides which commit to materialise after it has fetched and
// resolved the configured ref.
func (Native) Clone(ctx context.Context, remoteURL, directory, ref string, auth transport.AuthMethod) (Repository, error) {
	if source, ok := localSource(remoteURL); ok {
		return cloneLocal(source, directory)
	}
	selected, err := remoteReference(ctx, remoteURL, ref, auth)
	if err != nil {
		return nil, err
	}
	// --no-tags: the catalog resolves refs itself and does not want every tag of
	// a busy repository pulled into a checkout it only uses for scanning.
	options := &git.CloneOptions{
		URL:        remoteURL,
		Auth:       auth,
		NoCheckout: true,
		Tags:       git.NoTags,
	}
	if selected != "" {
		options.ReferenceName = selected
		options.SingleBranch = true
		options.Depth = 1
	}
	repository, err := git.PlainCloneContext(ctx, directory, false, options)
	if err != nil && options.Depth > 0 && strings.Contains(err.Error(), "unsupported capability: shallow") {
		// Older transports can advertise refs without supporting shallow packs.
		// Keep the selected ref, but retry without a depth limit.
		if removeErr := os.RemoveAll(directory); removeErr != nil {
			return nil, fmt.Errorf("clean up failed shallow clone: %w", removeErr)
		}
		options.Depth = 0
		repository, err = git.PlainCloneContext(ctx, directory, false, options)
	}
	if err != nil {
		return nil, err
	}
	return &nativeRepository{repository: repository, directory: directory}, nil
}

// Open opens an existing checkout.
func (Native) Open(directory string) (Repository, error) {
	repository, err := git.PlainOpen(directory)
	if err != nil {
		return nil, err
	}
	return &nativeRepository{repository: repository, directory: directory, localSource: localRemote(directory)}, nil
}

// nativeRepository is the go-git backed Repository.
type nativeRepository struct {
	repository *git.Repository
	directory  string
	// localSource is the source directory of a locally cloned repository, and
	// empty for one with a real remote.
	localSource string
}

func (r *nativeRepository) RemoteURL() (string, error) {
	remote, err := r.repository.Remote("origin")
	if err != nil {
		return "", err
	}
	if len(remote.Config().URLs) == 0 {
		return "", fmt.Errorf("origin has no URL")
	}
	return remote.Config().URLs[0], nil
}

// catalogRefSpecs mirror the refspecs the previous implementation passed to
// `git fetch`: branches land under refs/remotes/origin/*, tags under refs/tags/*,
// and both are forced so a rewritten upstream branch is not rejected.
var catalogRefSpecs = []config.RefSpec{
	"+refs/heads/*:refs/remotes/origin/*",
	"+refs/tags/*:refs/tags/*",
}

// Fetch updates the remote-tracking refs and tags.
func (r *nativeRepository) Fetch(ctx context.Context, ref string, auth transport.AuthMethod) error {
	if r.localSource != "" {
		// A local remote has no protocol to speak: re-copying the object store
		// and re-mirroring the refs is what `git fetch` would have done.
		return syncLocal(r.repository, r.localSource)
	}
	if r.isPartial() {
		remoteURL, err := r.RemoteURL()
		if err != nil {
			return err
		}
		selected, err := remoteReference(ctx, remoteURL, ref, auth)
		if err != nil {
			return err
		}
		if selected != "" {
			return r.fetchPartial(ctx, selected, auth, false)
		}
		if isCommitHash(ref) && r.repository.Storer.HasEncodedObject(plumbing.NewHash(ref)) == nil {
			return nil
		}
	}
	remoteURL, err := r.RemoteURL()
	if err != nil {
		return err
	}
	selected, err := remoteReference(ctx, remoteURL, ref, auth)
	if err != nil {
		return err
	}
	options := &git.FetchOptions{
		RemoteName: "origin",
		Auth:       auth,
		Force:      true,
		Prune:      true,
		Tags:       git.NoTags,
		RefSpecs:   catalogRefSpecs,
	}
	if selected != "" {
		options.RefSpecs = []config.RefSpec{selectedRefSpec(selected)}
	}
	err = r.repository.FetchContext(ctx, options)
	// A fetch that changes nothing is a success, exactly as `git fetch` returns 0.
	if errors.Is(err, git.NoErrAlreadyUpToDate) {
		return nil
	}
	return err
}

// remoteReference resolves the configured ref against advertised refs. A full
// commit hash cannot be mapped to a branch and keeps the full-fetch fallback.
func remoteReference(ctx context.Context, remoteURL, ref string, auth transport.AuthMethod) (plumbing.ReferenceName, error) {
	if isCommitHash(ref) {
		return "", nil
	}
	remote := git.NewRemote(memory.NewStorage(), &config.RemoteConfig{Name: "origin", URLs: []string{remoteURL}})
	refs, err := remote.ListContext(ctx, &git.ListOptions{Auth: auth})
	if err != nil {
		return "", err
	}
	short := strings.TrimPrefix(strings.TrimPrefix(ref, "refs/heads/"), "refs/tags/")
	branch := plumbing.NewBranchReferenceName(short)
	tag := plumbing.NewTagReferenceName(short)
	wanted := []plumbing.ReferenceName{branch, tag}
	if strings.HasPrefix(ref, "refs/tags/") {
		wanted = []plumbing.ReferenceName{tag}
	} else if strings.HasPrefix(ref, "refs/heads/") {
		wanted = []plumbing.ReferenceName{branch}
	}
	for _, name := range wanted {
		for _, candidate := range refs {
			if candidate.Name() == name {
				return name, nil
			}
		}
	}
	return "", fmt.Errorf("ref %q was not advertised by the remote", ref)
}

func selectedRefSpec(name plumbing.ReferenceName) config.RefSpec {
	if name.IsTag() {
		return config.RefSpec("+" + name.String() + ":" + name.String())
	}
	short := strings.TrimPrefix(name.String(), "refs/heads/")
	return config.RefSpec("+" + name.String() + ":" + plumbing.NewRemoteReferenceName("origin", short).String())
}

func isCommitHash(ref string) bool {
	if len(ref) != 40 {
		return false
	}
	for _, char := range ref {
		if !strings.ContainsRune("0123456789abcdefABCDEF", char) {
			return false
		}
	}
	return true
}

// Resolve resolves a revision to the commit it names.
func (r *nativeRepository) Resolve(revision string) (plumbing.Hash, error) {
	hash, err := r.repository.ResolveRevision(plumbing.Revision(revision))
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if hash == nil || hash.IsZero() {
		return plumbing.ZeroHash, plumbing.ErrReferenceNotFound
	}
	return *hash, nil
}

// Materialize makes the worktree an image of commit.
func (r *nativeRepository) Materialize(commit plumbing.Hash, selection []string) error {
	return r.materialize(commit, selection)
}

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

	var failures []error
	err = iter.ForEach(func(object plumbing.EncodedObject) error {
		// HasEncodedObject returns nil when the object is already there, and an
		// object is immutable and content-addressed, so that is the whole
		// "already synced" test.
		if target.Storer.HasEncodedObject(object.Hash()) == nil {
			return nil
		}
		if _, err := target.Storer.SetEncodedObject(object); err != nil {
			failures = append(failures, err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return errors.Join(failures...)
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
