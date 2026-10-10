package store

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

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

func (s *stubLearnedResourceStore) Owners(_ context.Context, key string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ownersCalls++
	if s.ownersErr != nil {
		return nil, s.ownersErr
	}
	var out []string
	seen := map[string]bool{}
	for _, e := range s.entries[key] {
		if !seen[e.ServerID] {
			seen[e.ServerID] = true
			out = append(out, e.ServerID)
		}
	}
	return out, nil
}

func (s *stubLearnedResourceStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return nil
}

func TestLearnedResourceRememberAndOwners(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryLearnedResourceStore()

	err := s.Remember(ctx, []contracts.LearnedResourceEntry{
		{Key: "res://a", ServerID: "srv-1", TTLMS: 60_000},
		{Key: "res://a", ServerID: "srv-2", TTLMS: 60_000},
		{Key: "res://b", ServerID: "srv-3", TTLMS: 60_000},
	})
	if err != nil {
		t.Fatalf("Remember: %v", err)
	}

	owners, err := s.Owners(ctx, "res://a")
	if err != nil {
		t.Fatalf("Owners: %v", err)
	}
	if len(owners) != 2 || owners[0] != "srv-1" || owners[1] != "srv-2" {
		t.Fatalf("Owners(res://a) = %v, want [srv-1 srv-2]", owners)
	}

	// Unknown key yields no owners and no error.
	none, err := s.Owners(ctx, "res://unknown")
	if err != nil {
		t.Fatalf("Owners unknown: %v", err)
	}
	if len(none) != 0 {
		t.Fatalf("Owners(unknown) = %v, want empty", none)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestLearnedResourceDedup(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryLearnedResourceStore()

	// The same server remembered repeatedly (push retries, multiple entries in
	// one push) must show up as a single owner.
	if err := s.Remember(ctx, []contracts.LearnedResourceEntry{
		{Key: "res://a", ServerID: "srv-1", TTLMS: 60_000},
		{Key: "res://a", ServerID: "srv-1", TTLMS: 60_000},
		{Key: "res://a", ServerID: "srv-1", TTLMS: 60_000},
	}); err != nil {
		t.Fatalf("Remember: %v", err)
	}

	owners, err := s.Owners(ctx, "res://a")
	if err != nil {
		t.Fatalf("Owners: %v", err)
	}
	if len(owners) != 1 || owners[0] != "srv-1" {
		t.Fatalf("Owners = %v, want [srv-1]", owners)
	}
}

func TestLearnedResourceTTLDefault(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Now()
	s := NewMemoryLearnedResourceStoreWith(MemoryLearnedResourceStoreOptions{Now: func() time.Time { return now }})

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
	s := NewMemoryLearnedResourceStore()

	if err := s.Remember(ctx, []contracts.LearnedResourceEntry{
		{Key: "res://a", ServerID: "short", TTLMS: 30},
		{Key: "res://a", ServerID: "long", TTLMS: 60_000},
	}); err != nil {
		t.Fatalf("Remember: %v", err)
	}

	if owners, _ := s.Owners(ctx, "res://a"); len(owners) != 2 {
		t.Fatalf("Owners = %v, want both owners", owners)
	}
	time.Sleep(80 * time.Millisecond)
	owners, err := s.Owners(ctx, "res://a")
	if err != nil {
		t.Fatalf("Owners: %v", err)
	}
	if len(owners) != 1 || owners[0] != "long" {
		t.Fatalf("Owners after expiry = %v, want [long]", owners)
	}
}

// TestLearnedResourcePrunesExpiredEntries pins the retention fix: the cache used
// to keep every entry (and its memory) for the lifetime of the process, because
// expiry was only evaluated at read time. An entry whose last owner has expired
// is now dropped, exactly as the TypeScript store does.
func TestLearnedResourcePrunesExpiredEntries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryLearnedResourceStore()

	if err := s.Remember(ctx, []contracts.LearnedResourceEntry{
		{Key: "res://a", ServerID: "srv-1", TTLMS: 20},
	}); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	time.Sleep(80 * time.Millisecond)
	if owners, _ := s.Owners(ctx, "res://a"); len(owners) != 0 {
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
	s := NewMemoryLearnedResourceStoreWith(MemoryLearnedResourceStoreOptions{MaxEntries: 3})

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
	if owners, _ := s.Owners(ctx, "res://f"); len(owners) != 1 {
		t.Fatalf("the newest entry was evicted: %v", owners)
	}
	if owners, _ := s.Owners(ctx, "res://a"); len(owners) != 0 {
		t.Fatalf("the oldest entry should have been evicted, got %v", owners)
	}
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

	layered := NewLayeredLearnedResourceStore(local, remote)
	owners, err := layered.Owners(ctx, "res://a")
	if err != nil {
		t.Fatalf("Owners: %v", err)
	}
	if len(owners) != 2 || owners[0] != "srv-1" || owners[1] != "srv-2" {
		t.Fatalf("Owners = %v, want union [srv-1 srv-2]", owners)
	}
}

func TestLayeredLearnedResourceRemoteFailureDegrades(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	local := newStubLearned()
	remote := newStubLearned()
	remote.ownersErr = errors.New("remote down")

	_ = local.Remember(ctx, []contracts.LearnedResourceEntry{{Key: "res://a", ServerID: "srv-local"}})

	layered := NewLayeredLearnedResourceStore(local, remote)
	owners, err := layered.Owners(ctx, "res://a")
	if err != nil {
		t.Fatalf("Owners must degrade gracefully, got error: %v", err)
	}
	if len(owners) != 1 || owners[0] != "srv-local" {
		t.Fatalf("Owners = %v, want local-only [srv-local]", owners)
	}
}

func TestLayeredLearnedResourceLocalFailureIsFatal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	local := newStubLearned()
	remote := newStubLearned()
	local.ownersErr = errors.New("local down")

	layered := NewLayeredLearnedResourceStore(local, remote)
	if _, err := layered.Owners(ctx, "res://a"); err == nil {
		t.Fatal("local Owners failure must surface to the caller")
	}
}

func TestLayeredLearnedResourceRememberBestEffortRemote(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	local := newStubLearned()
	remote := newStubLearned()
	remote.rememberErr = errors.New("remote down")

	layered := NewLayeredLearnedResourceStore(local, remote)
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

	layered := NewLayeredLearnedResourceStore(local, nil)
	owners, err := layered.Owners(ctx, "res://a")
	if err != nil {
		t.Fatalf("Owners: %v", err)
	}
	if len(owners) != 1 || owners[0] != "srv-1" {
		t.Fatalf("Owners = %v, want [srv-1]", owners)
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
	layered := NewLayeredLearnedResourceStore(local, remote)
	if err := layered.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !local.closed || !remote.closed {
		t.Fatalf("Close must close both layers: local=%v remote=%v", local.closed, remote.closed)
	}
}

func TestLearnedResourceConcurrentAccess(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryLearnedResourceStore()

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
				_, _ = s.Owners(ctx, "res://a")
				_, _ = s.Owners(ctx, "res://b")
			}
		}(g)
	}
	wg.Wait()
}

// TestRemoteLearnedResourceStoreTalksToTheManager pins the mirror protocol: the
// Manager endpoint, the control credential, and the {serverIds} response shape.
func TestRemoteLearnedResourceStoreTalksToTheManager(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var sawPush, sawLookup http.Header
	var pushed contracts.LearnedResourcePush

	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/learned-resources" {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodPost:
			sawPush = r.Header.Clone()
			_ = json.NewDecoder(r.Body).Decode(&pushed)
			w.WriteHeader(http.StatusAccepted)
		case http.MethodGet:
			sawLookup = r.Header.Clone()
			_ = json.NewEncoder(w).Encode(contracts.LearnedResourceLookup{ServerIDs: []string{"srv-1", "srv-2"}})
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(manager.Close)

	// A bare host:port address is normalized, exactly as the TypeScript store does.
	store := NewRemoteLearnedResourceStore(strings.TrimPrefix(manager.URL, "http://"), "control-token", 0)
	entries := []contracts.LearnedResourceEntry{{Key: strings.Repeat("ab", 32), ServerID: "srv-1", TTLMS: 60000}}
	if err := store.Remember(ctx, entries); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if got := sawPush.Get("Authorization"); got != "Bearer control-token" {
		t.Fatalf("push Authorization = %q", got)
	}
	if len(pushed.Entries) != 1 || pushed.Entries[0].ServerID != "srv-1" {
		t.Fatalf("pushed = %+v", pushed)
	}

	owners, err := store.Owners(ctx, strings.Repeat("ab", 32))
	if err != nil {
		t.Fatalf("Owners: %v", err)
	}
	if len(owners) != 2 || owners[0] != "srv-1" || owners[1] != "srv-2" {
		t.Fatalf("owners = %v", owners)
	}
	if got := sawLookup.Get("Authorization"); got != "Bearer control-token" {
		t.Fatalf("lookup Authorization = %q", got)
	}

	// A non-2xx response is an error, so the layered store can degrade to local.
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(broken.Close)
	if err := NewRemoteLearnedResourceStore(broken.URL, "", 0).Remember(ctx, entries); err == nil {
		t.Fatal("a failing push must be reported so the caller can log and continue")
	}
	if _, err := NewRemoteLearnedResourceStore(broken.URL, "", 0).Owners(ctx, "key"); err == nil {
		t.Fatal("a failing lookup must be reported")
	}
}
