package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/mcp-platform/contracts"
	sourcecatalog "github.com/mcp-platform/manager/internal/source/catalog"
)

// prepareBuildContext exports a private snapshot of the requested commit.
// Later catalog syncs and checkout removal cannot change its contents.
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
		if !view.Spec.Enabled {
			continue
		}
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
			if view.Checkout != nil && strings.EqualFold(view.Checkout.Commit, commit) {
				matching = append(matching, view)
			}
		}
		candidates = matching
	}
	if len(candidates) != 1 {
		return "", cleanup, fmt.Errorf("build must resolve to one enabled repository; provide repositoryId and a matching repositoryUrl")
	}
	repository := candidates[0]
	if commit == "" && repository.Checkout != nil {
		commit = repository.Checkout.Commit
	}
	if !plumbing.IsHash(commit) {
		return "", cleanup, fmt.Errorf("build requires a resolved Git commit")
	}
	if filepath.IsAbs(contextPath) || filepath.IsAbs(filepath.FromSlash(subdirectory)) {
		return "", cleanup, fmt.Errorf("repository build context and subdirectory must be relative")
	}
	relative := filepath.Join(filepath.FromSlash(subdirectory), contextPath)
	if !filepath.IsLocal(relative) {
		return "", cleanup, fmt.Errorf("build context escapes the repository")
	}
	snapshotRoot, err := os.MkdirTemp("", "mcp-build-source-")
	if err != nil {
		return "", cleanup, fmt.Errorf("create build source snapshot: %w", err)
	}
	removeSnapshot := func() { _ = os.RemoveAll(snapshotRoot) }
	directory, err := exportBuildDirectory(ctx, service, repository.Spec, plumbing.NewHash(commit), snapshotRoot, relative)
	if err != nil {
		removeSnapshot()
		return "", cleanup, err
	}
	return directory, removeSnapshot, nil
}

func exportBuildDirectory(ctx context.Context, service *sourcecatalog.Service, spec contracts.RepositorySpec, commit plumbing.Hash, snapshot, relative string) (string, error) {
	// Partial clones need only the blobs under the selected top-level directory.
	var exportSelection []string
	if relative != "." {
		exportSelection = []string{strings.Split(relative, string(filepath.Separator))[0]}
	}
	if err := service.ExportBuildContext(ctx, spec.ID, spec.URL, commit, snapshot, exportSelection); err != nil {
		return "", fmt.Errorf("prepare committed build source: %w", err)
	}
	// A committed symlink must not make Docker send files outside the snapshot.
	directory := filepath.Join(snapshot, relative)
	resolved, err := filepath.EvalSymlinks(directory)
	if err != nil && len(exportSelection) > 0 && buildPathHasSymlink(snapshot, relative) {
		// The context can point through a committed symlink into another
		// top-level directory. Hydrate that target on demand, then retain the
		// existing containment check below.
		if exportErr := service.ExportBuildContext(ctx, spec.ID, spec.URL, commit, snapshot, nil); exportErr != nil {
			return "", fmt.Errorf("prepare symlinked build context: %w", exportErr)
		}
		resolved, err = filepath.EvalSymlinks(directory)
	}
	if err != nil {
		return "", fmt.Errorf("resolve build context: %w", err)
	}
	relative, err = filepath.Rel(snapshot, resolved)
	if err != nil || !filepath.IsLocal(relative) {
		return "", fmt.Errorf("build context symlink escapes the repository")
	}
	return directory, nil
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
