package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/mcp-platform/contracts"
	sourcecatalog "github.com/mcp-platform/manager/internal/source/catalog"
	"github.com/mcp-platform/manager/internal/source/gitrepo"
)

var buildCommitPattern = regexp.MustCompile(`^[a-fA-F0-9]{7,64}$`)

// prepareBuildContext pins a repository build to copied Git objects and the
// requested commit. Catalog syncs can then change or remove their own checkout
// without changing the image being built or its recorded provenance.
func prepareBuildContext(ctx context.Context, service *sourcecatalog.Service, repositoryID, repositoryURL, commit, subdirectory, contextPath string) (string, func(), error) {
	cleanup := func() {}
	contextPath = strings.TrimSpace(contextPath)
	if contextPath == "" {
		contextPath = "."
	}
	contextPath = filepath.FromSlash(contextPath)
	if repositoryID == "" && repositoryURL == "" && commit == "" {
		// An explicit absolute local context has no repository provenance.
		// Missing identity must never silently turn into a build of our cwd.
		if !filepath.IsAbs(contextPath) {
			return "", cleanup, fmt.Errorf("build requires a repository identity or an explicit absolute local context")
		}
		return contextPath, cleanup, nil
	}
	if service == nil {
		return "", cleanup, fmt.Errorf("build repository catalog is unavailable")
	}
	views, err := service.List(ctx)
	if err != nil {
		return "", cleanup, fmt.Errorf("resolve build repository: %w", err)
	}
	var candidates []contracts.CatalogEntryView
	for _, view := range views {
		if repositoryID != "" && view.Spec.ID != repositoryID {
			continue
		}
		if repositoryURL != "" && view.Spec.URL != repositoryURL {
			continue
		}
		candidates = append(candidates, view)
	}
	if len(candidates) > 1 && commit != "" {
		var matching []contracts.CatalogEntryView
		for _, view := range candidates {
			if view.Checkout != nil && view.Checkout.Commit == commit {
				matching = append(matching, view)
			}
		}
		candidates = matching
	}
	if len(candidates) != 1 {
		return "", cleanup, fmt.Errorf("build repository must resolve uniquely; provide repositoryId and a matching repositoryUrl")
	}
	repository := candidates[0]
	if commit == "" && repository.Checkout != nil {
		commit = repository.Checkout.Commit
	}
	if !buildCommitPattern.MatchString(commit) {
		return "", cleanup, fmt.Errorf("build requires a resolved Git commit")
	}
	if filepath.IsAbs(contextPath) || filepath.IsAbs(filepath.FromSlash(subdirectory)) {
		return "", cleanup, fmt.Errorf("repository build context and subdirectory must be relative")
	}
	snapshotRoot, err := os.MkdirTemp("", "mcp-build-source-")
	if err != nil {
		return "", cleanup, fmt.Errorf("create build source snapshot: %w", err)
	}
	cleanup = func() { _ = os.RemoveAll(snapshotRoot) }
	snapshot := filepath.Join(snapshotRoot, "checkout")
	directory := filepath.Join(snapshot, filepath.FromSlash(subdirectory), contextPath)
	relative, err := filepath.Rel(snapshot, directory)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		cleanup()
		return "", func() {}, fmt.Errorf("build context escapes the repository")
	}
	// The content is read out of the catalog checkout's object database, keyed by
	// commit, rather than cloned and then checked out. The objects of the pinned
	// commit stay in that database even after another sync moves HEAD, so the
	// snapshot neither races a sync nor copies the repository aside. It also
	// carries no `.git` directory: the build context is the source tree.
	//
	// This replaces `git clone --no-hardlinks --no-checkout` + `git checkout
	// --detach`, which needed the git binary the image no longer ships.
	// Export only the top-level directory containing the build context. This
	// avoids reading blobs deliberately omitted by a partial clone.
	var exportSelection []string
	if relative != "." {
		exportSelection = []string{strings.Split(relative, string(filepath.Separator))[0]}
	}
	if err := service.HydrateBuildContext(ctx, repository.Spec, plumbing.NewHash(commit), exportSelection); err != nil {
		cleanup()
		return "", func() {}, fmt.Errorf("hydrate committed build source: %w", err)
	}
	if err := gitrepo.ExportTreeSelected(service.CheckoutDirectory(repository.Spec.ID), commit, snapshot, exportSelection); err != nil {
		cleanup()
		return "", func() {}, fmt.Errorf("prepare committed build source: %w", err)
	}
	// A committed symlink must not make Docker send files outside the snapshot.
	resolved, err := filepath.EvalSymlinks(directory)
	if err != nil && len(exportSelection) > 0 && buildPathHasSymlink(snapshot, relative) {
		// The context can point through a committed symlink into another
		// top-level directory. Hydrate that target on demand, then retain the
		// existing containment check below.
		if hydrateErr := service.HydrateBuildContext(ctx, repository.Spec, plumbing.NewHash(commit), nil); hydrateErr != nil {
			cleanup()
			return "", func() {}, fmt.Errorf("hydrate symlinked build context: %w", hydrateErr)
		}
		if exportErr := gitrepo.ExportTree(service.CheckoutDirectory(repository.Spec.ID), commit, snapshot); exportErr != nil {
			cleanup()
			return "", func() {}, fmt.Errorf("prepare symlinked build context: %w", exportErr)
		}
		resolved, err = filepath.EvalSymlinks(directory)
	}
	if err != nil {
		cleanup()
		return "", func() {}, fmt.Errorf("resolve build context: %w", err)
	}
	relative, err = filepath.Rel(snapshot, resolved)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		cleanup()
		return "", func() {}, fmt.Errorf("build context symlink escapes the repository")
	}
	return directory, cleanup, nil
}

func buildPathHasSymlink(root, relative string) bool {
	path := root
	for _, component := range strings.Split(relative, string(filepath.Separator)) {
		path = filepath.Join(path, component)
		info, err := os.Lstat(path)
		if err != nil {
			return false
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}
