// Package gitrepo owns the Git operations the catalog drives.
//
// It replaces the installed `git` binary the catalog used to shell out to
// (internal/sourcecatalog/gitcli). That process boundary was one of the three reasons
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
	"os"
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
