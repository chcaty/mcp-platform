package catalog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"sort"

	"github.com/mcp-platform/contracts"
)

// ErrDeclaredRepositories means repository definitions are owned by a file.
var ErrDeclaredRepositories = errors.New("repositories are managed by MCP_REPOSITORIES_FILE")

var ErrRepositoryExists = errors.New("repository ID is already registered")

// Create registers a repository only if its ID is available.
func (s *Service) Create(ctx context.Context, spec contracts.RepositorySpec) (*contracts.CatalogEntryView, error) {
	return s.put(ctx, spec, true)
}

// Put registers or updates a repository and syncs it. A git failure is recorded
// in the returned entry's Error field; only an invalid specification or a store
// failure or context cancellation is returned as an error. Cancellation after
// registration keeps the new specification but does not publish a failed sync.
func (s *Service) Put(ctx context.Context, spec contracts.RepositorySpec) (*contracts.CatalogEntryView, error) {
	return s.put(ctx, spec, false)
}

func (s *Service) put(ctx context.Context, spec contracts.RepositorySpec, createOnly bool) (*contracts.CatalogEntryView, error) {
	if s.declared {
		return nil, ErrDeclaredRepositories
	}
	normalized, _, err := s.normalizeRepositorySpec(spec)
	if err != nil {
		return nil, err
	}
	spec = normalized
	var view *contracts.CatalogEntryView
	err = s.locks.RunContext(ctx, s.CheckoutDirectory(spec.ID), func() error {
		if _, err := s.mutate(ctx, func(document *Document) error {
			if _, exists := document.Repositories[spec.ID]; exists && createOnly {
				return ErrRepositoryExists
			}
			document.Repositories[spec.ID] = spec
			return nil
		}); err != nil {
			return err
		}
		if spec.Enabled {
			if err := s.storeCheckout(ctx, s.syncCheckout(ctx, spec)); err != nil {
				return err
			}
		}
		var err error
		view, err = s.Get(ctx, spec.ID)
		return err
	})
	return view, err
}

// storeCheckout publishes the result of a scan while its repository lock is held.
func (s *Service) storeCheckout(ctx context.Context, entry Entry) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	spec := entry.Spec
	if entry.Error != "" {
		slog.Warn("catalog repository sync failed", "repoId", spec.ID, "error", entry.Error)
	}
	_, err := s.mutate(ctx, func(document *Document) error {
		if entry.Error != "" {
			previous, ok := document.Checkouts[spec.ID]
			if ok && previous.Checkout != nil && previous.Checkout.Commit != "" && reflect.DeepEqual(previous.Spec, spec) {
				// A transient Git failure must not erase the last successfully
				// scanned services. The error still reports the failed refresh.
				previous.Error = entry.Error
				document.Checkouts[spec.ID] = previous
				return nil
			}
		}
		document.Checkouts[spec.ID] = entry
		return nil
	})
	return err
}

// Remove deregisters a repository and forgets its checkout.
func (s *Service) Remove(ctx context.Context, repoID string) error {
	if s.declared {
		return ErrDeclaredRepositories
	}
	directory, err := s.removalDirectory(repoID)
	if err != nil {
		return err
	}
	return s.locks.RunContext(ctx, s.CheckoutDirectory(repoID), func() error {
		if _, err := s.mutate(ctx, func(document *Document) error {
			delete(document.Repositories, repoID)
			delete(document.Checkouts, repoID)
			return nil
		}); err != nil {
			return err
		}
		return os.RemoveAll(directory)
	})
}

// Sync clones/fetches the given repositories (all enabled ones when ids is
// empty) and rescans their MCP directories. A per-repository git failure is
// stored in that entry's Error field instead of aborting the sync.
func (s *Service) Sync(ctx context.Context, ids []string) error {
	document, err := s.document(ctx)
	if err != nil {
		return err
	}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	specs := make([]contracts.RepositorySpec, 0, len(document.Repositories))
	for _, spec := range document.Repositories {
		if !spec.Enabled {
			continue
		}
		if len(ids) > 0 && !wanted[spec.ID] {
			continue
		}
		specs = append(specs, spec)
	}
	sort.Slice(specs, func(left, right int) bool { return specs[left].ID < specs[right].ID })

	for _, spec := range specs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.locks.RunContext(ctx, s.CheckoutDirectory(spec.ID), func() error {
			latest, err := s.document(ctx)
			if err != nil {
				return err
			}
			current, exists := latest.Repositories[spec.ID]
			if !exists || !current.Enabled {
				return nil
			}
			return s.storeCheckout(ctx, s.syncCheckout(ctx, current))
		}); err != nil {
			return err
		}
	}
	return nil
}

// ResolveBuildSource captures a manifest and its repository URL under the same
// checkout lock. Scanning the configured ref refreshes the catalog, while an
// explicit build ref leaves the published catalog snapshot alone.
func (s *Service) ResolveBuildSource(ctx context.Context, repoID, mcpID, ref string) (*contracts.CatalogMcp, string, error) {
	var resolved *contracts.CatalogMcp
	var repositoryURL string
	err := s.locks.RunContext(ctx, s.CheckoutDirectory(repoID), func() error {
		document, err := s.document(ctx)
		if err != nil {
			return err
		}
		spec, ok := document.Repositories[repoID]
		if !ok || !spec.Enabled {
			return fmt.Errorf("repository %q is not registered or enabled", repoID)
		}
		if ref != "" {
			spec.Ref = ref
		}
		entry := s.syncCheckout(ctx, spec)
		if err := ctx.Err(); err != nil {
			return err
		}
		if ref == "" {
			if err := s.storeCheckout(ctx, entry); err != nil {
				return err
			}
		}
		if entry.Error != "" {
			return fmt.Errorf("sync repository %q at ref %q: %s", repoID, spec.Ref, entry.Error)
		}
		mcp, ok := entry.Mcps[mcpID]
		if !ok {
			return fmt.Errorf("MCP %q was not found in repository %q at ref %q", mcpID, repoID, spec.Ref)
		}
		resolved = &mcp
		repositoryURL = spec.URL
		return nil
	})
	return resolved, repositoryURL, err
}
