package catalog

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/skill"
	mcpsource "github.com/mcp-platform/manager/internal/source"
	"github.com/mcp-platform/manager/internal/source/gitrepo"
)

// resolveCommit resolves a short ref, a fully-qualified ref or a 40-character
// SHA to the commit it names.
//
// Neither qualified name exists verbatim after the fetch: branches land in
// refs/remotes/origin/* and tags in refs/tags/*, so the ref is qualified again
// here. An explicit ref must resolve exactly; it never falls back to the
// default branch, which would build and pin an unexpected commit.
func resolveCommit(repository gitrepo.Repository, ref string) (string, error) {
	var candidates []string
	switch {
	case plumbing.IsHash(ref):
		candidates = []string{strings.ToLower(ref)}
	case strings.HasPrefix(ref, "refs/heads/"):
		candidates = []string{"refs/remotes/origin/" + strings.TrimPrefix(ref, "refs/heads/")}
	case strings.HasPrefix(ref, "refs/"):
		candidates = []string{ref}
	default:
		// Preserve the platform's branch-first policy only for short names.
		// Explicit refs and commit IDs must never resolve to a substitute.
		candidates = []string{"refs/remotes/origin/" + ref, "refs/tags/" + ref}
	}
	for _, candidate := range candidates {
		hash, err := repository.Resolve(candidate)
		if err != nil {
			continue
		}
		return hash.String(), nil
	}
	return "", fmt.Errorf("ref %q could not be resolved in the repository", ref)
}

// cloneCheckout selects filtered transfer when the opener supports it.
func (s *Service) cloneCheckout(ctx context.Context, url, directory, ref string, selection []string, auth transport.AuthMethod) (gitrepo.Repository, error) {
	if selected, ok := s.git.(interface {
		CloneSelected(context.Context, string, string, string, []string, transport.AuthMethod) (gitrepo.Repository, error)
	}); ok {
		return selected.CloneSelected(ctx, url, directory, ref, selection, auth)
	}
	return s.git.Clone(ctx, url, directory, ref, auth)
}

// ExportBuildContext fetches missing blobs and copies a pinned source tree
// while repository updates and checkout removal are excluded.
func (s *Service) ExportBuildContext(ctx context.Context, id, expectedURL string, commit plumbing.Hash, target string, selection []string) error {
	directory := s.CheckoutDirectory(id)
	return s.locks.RunContext(ctx, directory, func() error {
		document, err := s.document(ctx)
		if err != nil {
			return err
		}
		spec, ok := document.Repositories[id]
		if !ok || !spec.Enabled || !gitrepo.SameRemoteURL(spec.URL, expectedURL) {
			return fmt.Errorf("build repository %q was removed, disabled or replaced", id)
		}
		repository, err := s.git.Open(directory)
		if err != nil {
			return err
		}
		origin, err := repository.RemoteURL()
		if err != nil {
			return fmt.Errorf("read origin for build repository %q: %w", id, err)
		}
		if !gitrepo.SameRemoteURL(origin, spec.URL) {
			return fmt.Errorf("checkout origin no longer matches build repository %q", id)
		}
		if err := s.hydrateBuildSelection(ctx, repository, spec, commit, selection); err != nil {
			return err
		}
		return gitrepo.ExportTreeSelected(directory, commit, target, selection)
	})
}

func (s *Service) hydrateBuildSelection(ctx context.Context, repository gitrepo.Repository, spec contracts.RepositorySpec, commit plumbing.Hash, selection []string) error {
	partial, ok := repository.(interface {
		HydrateSelected(context.Context, plumbing.Hash, []string, transport.AuthMethod) error
	})
	if !ok {
		return nil
	}
	if state, ok := repository.(interface{ IsPartial() bool }); ok && !state.IsPartial() {
		return nil
	}
	credentials, err := s.credentialEnvironment(ctx, spec)
	if err != nil {
		return err
	}
	return partial.HydrateSelected(ctx, commit, selection, credentials.auth)
}

// syncCheckout performs the clone/fetch/materialize/scan sequence for one
// repository. The caller must hold the checkout's keyed lock.
func (s *Service) syncCheckout(ctx context.Context, spec contracts.RepositorySpec) Entry {
	directory := s.CheckoutDirectory(spec.ID)
	syncedAt := time.Now().UTC().Format(time.RFC3339Nano)
	fail := func(message string) Entry {
		return failedEntry(spec, directory, message)
	}
	selection, err := parseSelectedMCPs(spec.MCPSelection)
	if err != nil {
		return fail(err.Error())
	}
	checkoutSelection := selection.IDs()
	if spec.DiscoversSkills() {
		checkoutSelection = nil
	}

	credentials, err := s.credentialEnvironment(ctx, spec)
	if err != nil {
		return fail(err.Error())
	}
	if err := os.MkdirAll(filepath.Dir(directory), 0o755); err != nil {
		return fail(err.Error())
	}
	var repository gitrepo.Repository
	if !s.git.IsRepository(directory) {
		if err := os.RemoveAll(directory); err != nil {
			return fail(err.Error())
		}
		repository, err = s.cloneCheckout(ctx, spec.URL, directory, spec.Ref, checkoutSelection, credentials.auth)
		if err != nil {
			return fail(fmt.Sprintf("git clone failed: %s", err))
		}
	} else {
		repository, err = s.git.Open(directory)
		if err != nil {
			return fail(fmt.Sprintf("git open failed: %s", err))
		}
		remoteURL, err := repository.RemoteURL()
		if err != nil {
			return fail(fmt.Sprintf("git origin failed: %s", err))
		}
		if !gitrepo.SameRemoteURL(remoteURL, spec.URL) {
			if err := os.RemoveAll(directory); err != nil {
				return fail(err.Error())
			}
			repository, err = s.cloneCheckout(ctx, spec.URL, directory, spec.Ref, checkoutSelection, credentials.auth)
			if err != nil {
				return fail(fmt.Sprintf("git clone failed: %s", err))
			}
		}
	}
	// A reviewed SHA is already in this checkout after discovery. Re-fetching a
	// raw SHA is rejected by some Git hosts, and a moving branch must not change
	// the exact object an operator approved. If the object has disappeared, let
	// resolveCommit fail rather than silently building another revision.
	_, pinErr := repository.Resolve(spec.Ref)
	if !plumbing.IsHash(spec.Ref) || pinErr != nil {
		if err := repository.Fetch(ctx, spec.Ref, credentials.auth); err != nil {
			return fail(fmt.Sprintf("git fetch failed: %s", err))
		}
	}
	commit, err := resolveCommit(repository, spec.Ref)
	if err != nil {
		return fail(err.Error())
	}
	if partial, ok := repository.(interface {
		HydrateSelected(context.Context, plumbing.Hash, []string, transport.AuthMethod) error
	}); ok {
		if err := partial.HydrateSelected(ctx, plumbing.NewHash(commit), checkoutSelection, credentials.auth); err != nil {
			return fail(fmt.Sprintf("git blob fetch failed: %s", err))
		}
	}
	// Materialize is where the old `sparse-checkout init --cone` /
	// `set --skip-checks` / `checkout --force --detach` / `clean -fdx` sequence
	// collapsed into one operation. Its cone semantics are the catalogue's:
	// root files always, plus the selected top-level directories.
	if err := repository.Materialize(plumbing.NewHash(commit), checkoutSelection); err != nil {
		return fail(fmt.Sprintf("git checkout failed: %s", err))
	}

	scan := mcpsource.ScanResult{}
	if spec.DiscoversMCPs() {
		scan, err = mcpsource.Scan(mcpsource.ScanOptions{
			RepoID: spec.ID, Commit: commit, Root: directory, DefaultImageNamespace: s.imageNamespace,
		})
		if err != nil {
			return fail(err.Error())
		}
	}
	for _, issue := range scan.Issues {
		slog.Warn("catalog scan issue", "repoId", spec.ID, "path", issue.Path, "message", issue.Message)
	}
	issues := make([]contracts.RepositoryScanIssue, 0, len(scan.Issues))
	for _, issue := range scan.Issues {
		issues = append(issues, contracts.RepositoryScanIssue{Subdir: issue.Path, Message: issue.Message})
	}
	skills := []skill.Record{}
	if spec.DiscoversSkills() {
		var skillIssues []contracts.RepositoryScanIssue
		skills, skillIssues, err = skill.Scan(ctx, directory, spec.ID, commit)
		if err != nil {
			return fail(err.Error())
		}
		issues = append(issues, skillIssues...)
	}
	mcps := make(map[string]contracts.CatalogMcp, len(scan.Mcps))
	for _, mcp := range scan.Mcps {
		if selection.IncludesSubdir(mcp.Subdir) {
			mcps[mcp.ID] = mcp
		}
	}
	if selection.Enabled() {
		// Validation is against the repository's directories, never against a
		// manifest: the selection names top-level directories, a selected
		// directory may legitimately hold no mcp.yaml at all, and the `id` a
		// manifest declares has no bearing on what gets pulled.
		for _, name := range selection.IDs() {
			if info, err := os.Stat(filepath.Join(directory, name)); err == nil && info.IsDir() {
				continue
			}
			issues = append(issues, contracts.RepositoryScanIssue{
				Subdir:  name,
				Message: "selected directory was not found in the repository; mcpSelection.mcpIds must name a top-level directory",
			})
		}
	}
	return Entry{
		Spec: spec,
		Checkout: &contracts.RepositoryCheckout{
			Directory: directory,
			Commit:    commit,
			SyncedAt:  syncedAt,
			Issues:    issues,
		},
		Mcps:   mcps,
		Skills: skills,
	}
}

// failedEntry records a sync failure in the catalog entry.
func failedEntry(spec contracts.RepositorySpec, directory, message string) Entry {
	return Entry{
		Spec: spec,
		Checkout: &contracts.RepositoryCheckout{
			Directory: directory,
			SyncedAt:  time.Now().UTC().Format(time.RFC3339Nano),
		},
		Mcps:  map[string]contracts.CatalogMcp{},
		Error: message,
	}
}
