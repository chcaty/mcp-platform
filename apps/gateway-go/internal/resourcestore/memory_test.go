package resourcestore

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestLearnedResourceRememberAndOwners(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemory()

	err := s.Remember(ctx, []contracts.LearnedResourceEntry{
		{Key: "res://a", ServerID: "srv-1", TTLMS: 60_000},
		{Key: "res://a", ServerID: "srv-2", TTLMS: 60_000},
		{Key: "res://b", ServerID: "srv-3", TTLMS: 60_000},
	})
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}

	owners, err := s.Targets(ctx, "res://a")
	if err != nil {
		t.Fatalf("Targets: %v", err)
	}
	if len(owners) != 2 || owners[0] != (contracts.LearnedResourceOwner{ServerID: "srv-1"}) || owners[1] != (contracts.LearnedResourceOwner{ServerID: "srv-2"}) {
		t.Fatalf("Targets(res://a) = %v, want [srv-1 srv-2]", owners)
	}

	// Unknown key yields no owners and no error.
	none, err := s.Targets(ctx, "res://unknown")
	if err != nil {
		t.Fatalf("Targets unknown: %v", err)
	}
	if len(none) != 0 {
		t.Fatalf("Targets(unknown) = %v, want empty", none)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestLearnedResourceDedup(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemory()

	// The same server remembered repeatedly (push retries, multiple entries in
	// one push) must show up as a single owner.
	if err := s.Remember(ctx, []contracts.LearnedResourceEntry{
		{Key: "res://a", ServerID: "srv-1", TTLMS: 60_000},
		{Key: "res://a", ServerID: "srv-1", TTLMS: 60_000},
		{Key: "res://a", ServerID: "srv-1", TTLMS: 60_000},
	}); err != nil {
		t.Fatalf("Remember: %v", err)
	}

	owners, err := s.Targets(ctx, "res://a")
	if err != nil {
		t.Fatalf("Targets: %v", err)
	}
	if len(owners) != 1 || owners[0] != (contracts.LearnedResourceOwner{ServerID: "srv-1"}) {
		t.Fatalf("Targets = %v, want [srv-1]", owners)
	}
}

func TestLearnedResourceTTLDefault(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Now()
	s := NewMemoryWith(MemoryOptions{Now: func() time.Time { return now }})

	// TTLMS <= 0 (including negative) falls back to the contract default.
	if err := s.Remember(ctx, []contracts.LearnedResourceEntry{
		{Key: "res://zero", ServerID: "srv-1", TTLMS: 0},
		{Key: "res://neg", ServerID: "srv-2", TTLMS: -5},
	}); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	for _, key := range []string{"res://zero", "res://neg"} {
		s.mu.Lock()
		expiresAt := s.routes[key].owners["srv-1"]
		if key == "res://neg" {
			expiresAt = s.routes[key].owners["srv-2"]
		}
		s.mu.Unlock()
		if got := expiresAt.Sub(now); got != contracts.LearnedResourceDefaultTTL {
			t.Fatalf("%s: expiry %v after now, want %v", key, got, contracts.LearnedResourceDefaultTTL)
		}
	}

	// An explicit TTL is honoured instead.
	if err := s.Remember(ctx, []contracts.LearnedResourceEntry{
		{Key: "res://short", ServerID: "srv-3", TTLMS: 5},
	}); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	s.mu.Lock()
	short := s.routes["res://short"].owners["srv-3"]
	s.mu.Unlock()
	if !short.Equal(now.Add(5 * time.Millisecond)) {
		t.Fatalf("explicit 5ms TTL not honoured: expiry %v", short)
	}

	// An oversized TTL is clamped, so one push cannot pin an entry forever.
	if err := s.Remember(ctx, []contracts.LearnedResourceEntry{
		{Key: "res://forever", ServerID: "srv-4", TTLMS: int64(24 * time.Hour / time.Millisecond)},
	}); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	s.mu.Lock()
	clamped := s.routes["res://forever"].owners["srv-4"]
	s.mu.Unlock()
	if !clamped.Equal(now.Add(contracts.LearnedResourceDefaultTTL)) {
		t.Fatalf("oversized TTL = %v, want the contract clamp", clamped.Sub(now))
	}
}

func TestLearnedResourceExpiry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemory()

	if err := s.Remember(ctx, []contracts.LearnedResourceEntry{
		{Key: "res://a", ServerID: "short", TTLMS: 30},
		{Key: "res://a", ServerID: "long", TTLMS: 60_000},
	}); err != nil {
		t.Fatalf("Remember: %v", err)
	}

	if owners, _ := s.Targets(ctx, "res://a"); len(owners) != 2 {
		t.Fatalf("Targets = %v, want both owners", owners)
	}
	time.Sleep(80 * time.Millisecond)
	owners, err := s.Targets(ctx, "res://a")
	if err != nil {
		t.Fatalf("Targets: %v", err)
	}
	if len(owners) != 1 || owners[0] != (contracts.LearnedResourceOwner{ServerID: "long"}) {
		t.Fatalf("Targets after expiry = %v, want [long]", owners)
	}
}

// TestLearnedResourcePrunesExpiredEntries pins the retention fix: the cache used
// to keep every entry (and its memory) for the lifetime of the process, because
// expiry was only evaluated at read time. An entry whose last owner has expired
// is now dropped, exactly as the TypeScript store does.
func TestLearnedResourcePrunesExpiredEntries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemory()

	if err := s.Remember(ctx, []contracts.LearnedResourceEntry{
		{Key: "res://a", ServerID: "srv-1", TTLMS: 20},
	}); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	time.Sleep(80 * time.Millisecond)
	if owners, _ := s.Targets(ctx, "res://a"); len(owners) != 0 {
		t.Fatalf("expired entry must be invisible, got %v", owners)
	}

	// The read dropped the now-empty route.
	s.mu.Lock()
	_, retained := s.routes["res://a"]
	s.mu.Unlock()
	if retained {
		t.Fatal("an entry whose last owner expired must be pruned, not retained")
	}

	// The next write also prunes, so a cache that is never read still shrinks.
	if err := s.Remember(ctx, []contracts.LearnedResourceEntry{
		{Key: "res://b", ServerID: "srv-1", TTLMS: 20},
	}); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	time.Sleep(80 * time.Millisecond)
	if err := s.Remember(ctx, []contracts.LearnedResourceEntry{
		{Key: "res://c", ServerID: "srv-1", TTLMS: 60_000},
	}); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	s.mu.Lock()
	_, keptB := s.routes["res://b"]
	s.mu.Unlock()
	if keptB {
		t.Fatal("a write must prune entries that already expired")
	}
}

// TestLearnedResourceEvictsBeyondTheBound pins the retention bound: a downstream
// that returns a fresh URI on every call must not grow the cache without limit.
func TestLearnedResourceEvictsBeyondTheBound(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryWith(MemoryOptions{MaxEntries: 3})

	for index := 0; index < 6; index++ {
		key := "res://" + string(rune('a'+index))
		if err := s.Remember(ctx, []contracts.LearnedResourceEntry{
			{Key: key, ServerID: "srv-1", TTLMS: 60_000},
		}); err != nil {
			t.Fatalf("Remember: %v", err)
		}
	}

	s.mu.Lock()
	size := len(s.routes)
	s.mu.Unlock()
	if size != 3 {
		t.Fatalf("cache holds %d entries, want the bound of 3", size)
	}
	// The newest entries survive: eviction is least-recently-touched first.
	if owners, _ := s.Targets(ctx, "res://f"); len(owners) != 1 {
		t.Fatalf("the newest entry was evicted: %v", owners)
	}
	if owners, _ := s.Targets(ctx, "res://a"); len(owners) != 0 {
		t.Fatalf("the oldest entry should have been evicted, got %v", owners)
	}
}

func TestLearnedResourceConcurrentAccess(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemory()

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				_ = s.Remember(ctx, []contracts.LearnedResourceEntry{
					{Key: "res://a", ServerID: "srv-1", TTLMS: 60_000},
					{Key: "res://b", ServerID: "srv-2", TTLMS: 1},
				})
				_, _ = s.Targets(ctx, "res://a")
				_, _ = s.Targets(ctx, "res://b")
			}
		}(g)
	}
	wg.Wait()
}
