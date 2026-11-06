package resourcestore

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/mcp-platform/contracts"
)

// stubLearnedResourceStore is a programmable fake for layered-store tests.
type stubLearnedResourceStore struct {
	mu          sync.Mutex
	entries     map[string][]contracts.LearnedResourceEntry
	rememberErr error
	ownersErr   error
	ownersCalls int
	remembered  [][]contracts.LearnedResourceEntry
	closed      bool
}

func newStubLearned() *stubLearnedResourceStore {
	return &stubLearnedResourceStore{entries: make(map[string][]contracts.LearnedResourceEntry)}
}

func (s *stubLearnedResourceStore) Remember(_ context.Context, entries []contracts.LearnedResourceEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.remembered = append(s.remembered, entries)
	if s.rememberErr != nil {
		return s.rememberErr
	}
	for _, e := range entries {
		s.entries[e.Key] = append(s.entries[e.Key], e)
	}
	return nil
}

func (s *stubLearnedResourceStore) Targets(_ context.Context, key string) ([]contracts.LearnedResourceOwner, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ownersCalls++
	if s.ownersErr != nil {
		return nil, s.ownersErr
	}
	var owners []contracts.LearnedResourceOwner
	for _, entry := range s.entries[key] {
		owners = append(owners, entry.Owner())
	}
	return contracts.MergeLearnedResourceOwners(owners), nil
}

func (s *stubLearnedResourceStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return nil
}

func TestLayeredLearnedResourceUnion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	local := newStubLearned()
	remote := newStubLearned()

	_ = local.Remember(ctx, []contracts.LearnedResourceEntry{{Key: "res://a", ServerID: "srv-1"}})
	_ = remote.Remember(ctx, []contracts.LearnedResourceEntry{
		{Key: "res://a", ServerID: "srv-1"}, // duplicated across layers
		{Key: "res://a", ServerID: "srv-2"},
	})

	layered := NewLayered(local, remote)
	owners, err := layered.Targets(ctx, "res://a")
	if err != nil {
		t.Fatalf("Targets: %v", err)
	}
	if len(owners) != 2 || owners[0] != (contracts.LearnedResourceOwner{ServerID: "srv-1"}) || owners[1] != (contracts.LearnedResourceOwner{ServerID: "srv-2"}) {
		t.Fatalf("Targets = %v, want union [srv-1 srv-2]", owners)
	}
}

func TestLayeredLearnedResourceRemoteFailureDegrades(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	local := newStubLearned()
	remote := newStubLearned()
	remote.ownersErr = errors.New("remote down")

	empty, err := NewLayered(local, remote).Targets(ctx, "res://unlearned")
	if err != nil || len(empty) != 0 {
		t.Fatalf("unavailable remote must preserve an empty local lookup: owners=%v err=%v", empty, err)
	}

	_ = local.Remember(ctx, []contracts.LearnedResourceEntry{{Key: "res://a", ServerID: "srv-local"}})

	layered := NewLayered(local, remote)
	owners, err := layered.Targets(ctx, "res://a")
	if err != nil {
		t.Fatalf("Targets must degrade gracefully, got error: %v", err)
	}
	if len(owners) != 1 || owners[0] != (contracts.LearnedResourceOwner{ServerID: "srv-local"}) {
		t.Fatalf("Targets = %v, want local-only [srv-local]", owners)
	}
}

func TestLayeredLearnedResourceLocalFailureIsFatal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	local := newStubLearned()
	remote := newStubLearned()
	local.ownersErr = errors.New("local down")

	layered := NewLayered(local, remote)
	if _, err := layered.Targets(ctx, "res://a"); err == nil {
		t.Fatal("local Targets failure must surface to the caller")
	}
}

func TestLayeredLearnedResourceRememberBestEffortRemote(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	local := newStubLearned()
	remote := newStubLearned()
	remote.rememberErr = errors.New("remote down")

	layered := NewLayered(local, remote)
	err := layered.Remember(ctx, []contracts.LearnedResourceEntry{{Key: "res://a", ServerID: "srv-1"}})
	if err != nil {
		t.Fatalf("remote Remember failure must not fail the request, got %v", err)
	}
	if len(local.remembered) != 1 {
		t.Fatalf("local store must still remember, got %+v", local.remembered)
	}

	// Local failure, however, does surface.
	local.rememberErr = errors.New("local down")
	if err := layered.Remember(ctx, nil); err == nil {
		t.Fatal("local Remember failure must surface")
	}
}

func TestLayeredLearnedResourceNilRemote(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	local := newStubLearned()
	_ = local.Remember(ctx, []contracts.LearnedResourceEntry{{Key: "res://a", ServerID: "srv-1"}})

	layered := NewLayered(local, nil)
	owners, err := layered.Targets(ctx, "res://a")
	if err != nil {
		t.Fatalf("Targets: %v", err)
	}
	if len(owners) != 1 || owners[0] != (contracts.LearnedResourceOwner{ServerID: "srv-1"}) {
		t.Fatalf("Targets = %v, want [srv-1]", owners)
	}
	if err := layered.Remember(ctx, []contracts.LearnedResourceEntry{{Key: "res://b", ServerID: "srv-1"}}); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if err := layered.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !local.closed {
		t.Fatal("Close must close the local store")
	}
}

func TestLayeredLearnedResourceCloseClosesBoth(t *testing.T) {
	t.Parallel()
	local := newStubLearned()
	remote := newStubLearned()
	layered := NewLayered(local, remote)
	if err := layered.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !local.closed || !remote.closed {
		t.Fatalf("Close must close both layers: local=%v remote=%v", local.closed, remote.closed)
	}
}
