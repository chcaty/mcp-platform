package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/packfile"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/capability"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/sideband"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
)

const partialMarker = "mcp-partial"

var errFilterUnsupported = errors.New("remote does not support Git blob filtering")

// CloneSelected uses a filtered pack when a directory selection can omit blobs.
// Servers without the filter capability retain the normal shallow clone path.
func (n Native) CloneSelected(ctx context.Context, remoteURL, directory, ref string, selection []string, auth transport.AuthMethod) (Repository, error) {
	if len(selection) == 0 || plumbing.IsHash(ref) {
		return n.Clone(ctx, remoteURL, directory, ref, auth)
	}
	if _, local := localSource(remoteURL); local {
		return n.Clone(ctx, remoteURL, directory, ref, auth)
	}
	selected, err := remoteReference(ctx, remoteURL, ref, auth)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return nil, err
	}
	repository, err := git.PlainInit(directory, false)
	if err != nil {
		return nil, err
	}
	if _, err := repository.CreateRemote(&config.RemoteConfig{Name: "origin", URLs: []string{remoteURL}}); err != nil {
		return nil, err
	}
	checkout := &nativeRepository{repository: repository, directory: directory}
	if err := checkout.fetchPartial(ctx, selected, auth, true); err != nil {
		if !errors.Is(err, errFilterUnsupported) {
			return nil, err
		}
		if err := os.RemoveAll(directory); err != nil {
			return nil, fmt.Errorf("remove unsupported partial checkout: %w", err)
		}
		return n.Clone(ctx, remoteURL, directory, ref, auth)
	}
	if err := os.WriteFile(filepath.Join(directory, ".git", partialMarker), []byte("blob:none\n"), 0o644); err != nil {
		return nil, err
	}
	return checkout, nil
}

func (r *nativeRepository) isPartial() bool {
	_, err := os.Stat(filepath.Join(r.directory, ".git", partialMarker))
	return err == nil
}

// IsPartial reports whether this checkout has an incomplete blob store.
func (r *nativeRepository) IsPartial() bool { return r.isPartial() }

func (r *nativeRepository) fetchPartial(ctx context.Context, selected plumbing.ReferenceName, auth transport.AuthMethod, initial bool) error {
	remoteURL, err := r.RemoteURL()
	if err != nil {
		return err
	}
	session, refs, err := uploadSession(ctx, remoteURL, auth)
	if err != nil {
		return err
	}
	defer session.Close()
	hash, ok := refs.References[selected.String()]
	if !ok {
		return fmt.Errorf("ref %q was not advertised by remote", selected)
	}
	name := plumbing.NewRemoteReferenceName("origin", strings.TrimPrefix(selected.String(), "refs/heads/"))
	if selected.IsTag() {
		name = selected
	}
	if !initial {
		if current, err := r.repository.Storer.Reference(name); err == nil && current.Hash() == hash {
			return nil
		}
	}
	if !refs.Capabilities.Supports(capability.Filter) {
		if initial {
			return errFilterUnsupported
		}
		if err := r.fetchCompleteCommit(ctx, hash, auth); err != nil {
			return err
		}
		return r.repository.Storer.SetReference(plumbing.NewHashReference(name, hash))
	}
	request := packp.NewUploadPackRequestFromCapabilities(refs.Capabilities)
	request.Wants = []plumbing.Hash{hash}
	request.Filter = packp.FilterBlobNone()
	request.Capabilities.Set(capability.Filter)
	if refs.Capabilities.Supports(capability.Shallow) {
		request.Capabilities.Set(capability.Shallow)
		request.Depth = packp.DepthCommits(1)
	}
	if err := receivePack(ctx, session, request, r.repository); err != nil {
		return err
	}
	return r.repository.Storer.SetReference(plumbing.NewHashReference(name, hash))
}

// HydrateSelected downloads only blobs required by the selected worktree.
// The commit and tree graph is already local after a blob:none fetch.
func (r *nativeRepository) HydrateSelected(ctx context.Context, commit plumbing.Hash, selection []string, auth transport.AuthMethod) error {
	if !r.isPartial() {
		return nil
	}
	commitObject, err := r.repository.CommitObject(commit)
	if err != nil {
		return err
	}
	tree, err := commitObject.Tree()
	if err != nil {
		return err
	}
	allowed := make(map[string]bool, len(selection))
	for _, path := range selection {
		allowed[path] = true
	}
	missing := make(map[plumbing.Hash]bool)
	var visit func(*object.Tree) error
	visit = func(current *object.Tree) error {
		for _, entry := range current.Entries {
			if entry.Mode == filemode.Dir {
				child, err := r.repository.TreeObject(entry.Hash)
				if err != nil {
					return err
				}
				if err := visit(child); err != nil {
					return err
				}
			} else if entry.Mode != filemode.Submodule && r.repository.Storer.HasEncodedObject(entry.Hash) != nil {
				missing[entry.Hash] = true
			}
		}
		return nil
	}
	for _, entry := range tree.Entries {
		if entry.Mode == filemode.Dir {
			if !allowed[entry.Name] && len(selection) > 0 {
				continue
			}
			child, err := r.repository.TreeObject(entry.Hash)
			if err != nil {
				return err
			}
			if err := visit(child); err != nil {
				return err
			}
		} else if entry.Mode != filemode.Submodule && r.repository.Storer.HasEncodedObject(entry.Hash) != nil {
			missing[entry.Hash] = true
		}
	}
	if len(missing) == 0 {
		return nil
	}
	wants := make([]plumbing.Hash, 0, len(missing))
	for hash := range missing {
		wants = append(wants, hash)
	}
	remoteURL, err := r.RemoteURL()
	if err != nil {
		return err
	}
	session, refs, err := uploadSession(ctx, remoteURL, auth)
	if err != nil {
		return err
	}
	defer session.Close()
	request := packp.NewUploadPackRequestFromCapabilities(refs.Capabilities)
	request.Wants = wants
	if err := receivePack(ctx, session, request, r.repository); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !blobWantRejected(err) {
			return fmt.Errorf("fetch selected Git blobs: %w", err)
		}
		// Some upload-pack servers advertise filtering but reject direct blob
		// wants. A full pack of this one shallow commit keeps the checkout usable.
		if err := r.fetchCompleteCommit(ctx, commit, auth); err != nil {
			return fmt.Errorf("fetch selected Git blobs (direct want and full-pack fallback): %w", err)
		}
	}
	for _, hash := range wants {
		if err := r.repository.Storer.HasEncodedObject(hash); err != nil {
			return fmt.Errorf("selected Git blob %s missing after fetch: %w", hash, err)
		}
	}
	return nil
}

func blobWantRejected(err error) bool {
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "not our ref") ||
		strings.Contains(message, "unadvertised object") ||
		strings.Contains(message, "want ") && strings.Contains(message, "not valid")
}

func (r *nativeRepository) fetchCompleteCommit(ctx context.Context, commit plumbing.Hash, auth transport.AuthMethod) error {
	remoteURL, err := r.RemoteURL()
	if err != nil {
		return err
	}
	session, refs, err := uploadSession(ctx, remoteURL, auth)
	if err != nil {
		return err
	}
	defer session.Close()
	request := packp.NewUploadPackRequestFromCapabilities(refs.Capabilities)
	request.Wants = []plumbing.Hash{commit}
	if refs.Capabilities.Supports(capability.Shallow) {
		request.Capabilities.Set(capability.Shallow)
		request.Depth = packp.DepthCommits(1)
	}
	return receivePack(ctx, session, request, r.repository)
}

func uploadSession(ctx context.Context, remoteURL string, auth transport.AuthMethod) (transport.UploadPackSession, *packp.AdvRefs, error) {
	endpoint, err := transport.NewEndpoint(remoteURL)
	if err != nil {
		return nil, nil, err
	}
	client, err := client.NewClient(endpoint)
	if err != nil {
		return nil, nil, err
	}
	session, err := client.NewUploadPackSession(endpoint, auth)
	if err != nil {
		return nil, nil, err
	}
	refs, err := session.AdvertisedReferencesContext(ctx)
	if err != nil {
		_ = session.Close()
		return nil, nil, err
	}
	return session, refs, nil
}

func receivePack(ctx context.Context, session transport.UploadPackSession, request *packp.UploadPackRequest, repository *git.Repository) error {
	response, err := session.UploadPack(ctx, request)
	if err != nil {
		return err
	}
	defer response.Close()
	var reader io.Reader = response
	if request.Capabilities.Supports(capability.Sideband64k) {
		reader = sideband.NewDemuxer(sideband.Sideband64k, reader)
	} else if request.Capabilities.Supports(capability.Sideband) {
		reader = sideband.NewDemuxer(sideband.Sideband, reader)
	}
	if err := packfile.UpdateObjectStorage(repository.Storer, reader); err != nil {
		return err
	}
	if len(response.Shallows) > 0 {
		shallows, err := repository.Storer.Shallow()
		if err != nil {
			return err
		}
		return repository.Storer.SetShallow(append(shallows, response.Shallows...))
	}
	return nil
}
