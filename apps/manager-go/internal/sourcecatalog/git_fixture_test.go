package sourcecatalog

import (
	"context"
	"errors"
	"os"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/mcp-platform/manager/internal/sourcecatalog/gitrepo"
)

// fakeCommit is a syntactically valid commit hash for tests that only need one.
const fakeCommit = "0123456789abcdef0123456789abcdef01234567"

// fakeGit is a gitrepo.Opener whose repositories answer from memory, so a sync
// can be exercised without a remote.
//
// It replaces the process-shaped runner the service used to take, and it records
// what the service asked of it — the clone decision, the fetch count, and the
// selection handed to Materialize — which is what the tests assert on now that
// there are no command lines to inspect.
type fakeGit struct {
	cloneErr       error
	fetchErr       error
	materializeErr error
	// resolutions maps a revision to the commit it names.
	resolutions map[string]string

	opened     int
	cloned     int
	fetched    int
	selections [][]string
	commits    []string
	// directory is where the fake pretends a checkout lives, so Materialize can
	// create it and the scan that follows has something to walk.
	directory string
	remoteURL string
	// onFetch runs at the start of every Fetch, so a test can cancel the sync's
	// context the way a shutdown would.
	onFetch func()
}

// newFakeGit returns a fake that resolves the branch `main` to fakeCommit.
func newFakeGit() *fakeGit {
	return &fakeGit{resolutions: map[string]string{
		"refs/remotes/origin/main": fakeCommit,
		"refs/tags/v1":             fakeCommit,
		fakeCommit:                 fakeCommit,
	}}
}

// IsRepository reports the checkout as present once it has been cloned: the
// second sync must open and fetch rather than clone again.
func (f *fakeGit) IsRepository(string) bool { return f.cloned > 0 }

func (f *fakeGit) Open(directory string) (gitrepo.Repository, error) {
	f.opened++
	f.directory = directory
	return f, nil
}

func (f *fakeGit) RemoteURL() (string, error) { return f.remoteURL, nil }

func (f *fakeGit) Clone(_ context.Context, remoteURL, directory, _ string, _ transport.AuthMethod) (gitrepo.Repository, error) {
	if f.cloneErr != nil {
		return nil, f.cloneErr
	}
	f.cloned++
	f.directory = directory
	f.remoteURL = remoteURL
	return f, nil
}

func (f *fakeGit) Fetch(context.Context, string, transport.AuthMethod) error {
	f.fetched++
	if f.onFetch != nil {
		f.onFetch()
	}
	return f.fetchErr
}

func (f *fakeGit) Resolve(revision string) (plumbing.Hash, error) {
	hash, ok := f.resolutions[revision]
	if !ok {
		return plumbing.ZeroHash, plumbing.ErrReferenceNotFound
	}
	return plumbing.NewHash(hash), nil
}

func (f *fakeGit) Materialize(commit plumbing.Hash, selection []string) error {
	f.selections = append(f.selections, append([]string(nil), selection...))
	f.commits = append(f.commits, commit.String())
	if f.materializeErr != nil {
		return f.materializeErr
	}
	// A real materialize writes the worktree, and the scan that follows reads it.
	if f.directory != "" {
		return os.MkdirAll(f.directory, 0o755)
	}
	return nil
}

// failingGit is a fake whose every operation fails, for tests that must not
// reach Git at all.
func failingGit() *fakeGit {
	return &fakeGit{fetchErr: errors.New("unexpected Git operation")}
}
