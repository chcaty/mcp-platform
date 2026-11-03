package resourcestore

import (
	"context"
	"log/slog"

	"github.com/mcp-platform/contracts"
)

// Layered tries local first, then the shared store.
type Layered struct {
	local  Store
	remote Store
}

// NewLayered creates a layered store.
func NewLayered(local, remote Store) *Layered {
	return &Layered{local: local, remote: remote}
}

// Remember applies the local write first and then pushes to the shared store.
//
// The local write is synchronous so an un-awaited call from the tool-call path
// is immediately visible to a read on the same replica; the shared push is
// best-effort, because a shared-store failure must never delay or fail a tool
// call that already succeeded.
func (s *Layered) Remember(ctx context.Context, entries []contracts.LearnedResourceEntry) error {
	if err := s.local.Remember(ctx, entries); err != nil {
		return err
	}
	if s.remote != nil {
		if err := s.remote.Remember(ctx, entries); err != nil {
			slog.Warn("learned-resource push failed", "error", err)
		}
	}
	return nil
}

// Owners unions both stores so a replica that never saw the tool call still
// resolves the URI while the shared store is reachable, and keeps working with
// local data when it is not.
func (s *Layered) Owners(ctx context.Context, key string) ([]string, error) {
	owners, err := s.Targets(ctx, key)
	return contracts.LearnedResourceServerIDs(owners), err
}

func (s *Layered) Targets(ctx context.Context, key string) ([]contracts.LearnedResourceOwner, error) {
	local, err := LookupTargets(ctx, s.local, key)
	if err != nil {
		return nil, err
	}
	if s.remote == nil {
		return local, nil
	}
	remote, err := LookupTargets(ctx, s.remote, key)
	if err != nil {
		slog.Warn("shared learned-resource lookup failed", "error", err)
		if len(local) == 0 {
			return nil, err
		}
		return local, nil
	}
	return contracts.MergeLearnedResourceOwners(local, remote), nil
}

// Close releases both layers.
func (s *Layered) Close() error {
	var firstErr error
	if s.remote != nil {
		if err := s.remote.Close(); err != nil {
			firstErr = err
		}
	}
	if err := s.local.Close(); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}
