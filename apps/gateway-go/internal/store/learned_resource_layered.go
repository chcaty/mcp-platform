package store

import (
	"context"
	"log/slog"

	"github.com/mcp-platform/contracts"
)

// LayeredLearnedResourceStore tries local first, then the shared store.
type LayeredLearnedResourceStore struct {
	local  LearnedResourceStore
	remote LearnedResourceStore
}

// NewLayeredLearnedResourceStore creates a layered store.
func NewLayeredLearnedResourceStore(local, remote LearnedResourceStore) *LayeredLearnedResourceStore {
	return &LayeredLearnedResourceStore{local: local, remote: remote}
}

// Remember applies the local write first and then pushes to the shared store.
//
// The local write is synchronous so an un-awaited call from the tool-call path
// is immediately visible to a read on the same replica; the shared push is
// best-effort, because a shared-store failure must never delay or fail a tool
// call that already succeeded.
func (s *LayeredLearnedResourceStore) Remember(ctx context.Context, entries []contracts.LearnedResourceEntry) error {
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
func (s *LayeredLearnedResourceStore) Owners(ctx context.Context, key string) ([]string, error) {
	local, err := s.local.Owners(ctx, key)
	if err != nil {
		return nil, err
	}
	if s.remote == nil {
		return local, nil
	}
	remote, err := s.remote.Owners(ctx, key)
	if err != nil {
		slog.Warn("shared learned-resource lookup failed", "error", err)
		return local, nil
	}
	seen := make(map[string]bool, len(local)+len(remote))
	union := make([]string, 0, len(local)+len(remote))
	for _, id := range append(append([]string{}, local...), remote...) {
		if !seen[id] {
			seen[id] = true
			union = append(union, id)
		}
	}
	return union, nil
}

// Close releases both layers.
func (s *LayeredLearnedResourceStore) Close() error {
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
