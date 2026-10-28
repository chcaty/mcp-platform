// Package resourcestore owns dynamic resource routing persistence and caches.
package resourcestore

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/mcp-platform/contracts"
)

// Store tracks ownership of dynamic resource URIs.
type Store interface {
	Remember(ctx context.Context, entries []contracts.LearnedResourceEntry) error
	Owners(ctx context.Context, key string) ([]string, error)
	Close() error
}

// Memory is the node-local learned-resource cache.
//
// It is always authoritative for what this replica observed: the local write is
// applied before any network call, so a `resources/read` that follows a
// `tools/call` on the same replica resolves even while the shared store is
// unreachable.
type Memory struct {
	mu         sync.Mutex
	routes     map[string]*memRoute
	maxEntries int
	clock      func() time.Time
}

type memRoute struct {
	owners    map[string]time.Time
	touchedAt time.Time
}

// MemoryOptions configures the local cache.
type MemoryOptions struct {
	// MaxEntries bounds retention; zero uses contracts.LearnedResourceMaxEntries.
	MaxEntries int
	// Now overrides the clock (tests).
	Now func() time.Time
}

// NewMemory creates an in-memory store with the default
// settings. Use NewMemoryWith when a caller needs to override
// the entry cap or the clock: a variadic "optional" argument silently ignored
// every extra value, which is not a shape Go callers can rely on.
func NewMemory() *Memory {
	return NewMemoryWith(MemoryOptions{})
}

// NewMemoryWith creates an in-memory store with explicit
// settings.
func NewMemoryWith(settings MemoryOptions) *Memory {
	maxEntries := settings.MaxEntries
	if maxEntries <= 0 {
		maxEntries = contracts.LearnedResourceMaxEntries
	}
	clock := settings.Now
	if clock == nil {
		clock = time.Now
	}
	return &Memory{
		routes:     make(map[string]*memRoute),
		maxEntries: maxEntries,
		clock:      clock,
	}
}

// Remember records ownership for each entry, capped and pruned like the
// TypeScript cache: only the first LearnedResourceMaxPush entries are applied,
// an existing owner's expiry is extended, and retention is bounded.
func (s *Memory) Remember(_ context.Context, entries []contracts.LearnedResourceEntry) error {
	if len(entries) > contracts.LearnedResourceMaxPush {
		entries = entries[:contracts.LearnedResourceMaxPush]
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock()
	for _, entry := range entries {
		route := s.routes[entry.Key]
		if route == nil {
			route = &memRoute{owners: make(map[string]time.Time)}
		}
		if expiry := now.Add(learnedResourceTTL(entry.TTLMS)); expiry.After(route.owners[entry.ServerID]) {
			route.owners[entry.ServerID] = expiry
		}
		route.touchedAt = now
		// Re-insert so map iteration does not, but recency still does: the
		// eviction pass below sorts by touchedAt explicitly.
		s.routes[entry.Key] = route
	}
	s.pruneLocked(now)
	return nil
}

// Owners returns the unexpired owners of one key, newest-first by server id.
func (s *Memory) Owners(_ context.Context, key string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	route := s.routes[key]
	if route == nil {
		return nil, nil
	}
	now := s.clock()
	owners := make([]string, 0, len(route.owners))
	for serverID, expiresAt := range route.owners {
		if expiresAt.After(now) {
			owners = append(owners, serverID)
		}
	}
	if len(owners) == 0 {
		delete(s.routes, key)
		return nil, nil
	}
	sort.Strings(owners)
	return owners, nil
}

// Close releases the cache.
func (s *Memory) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.routes = make(map[string]*memRoute)
	return nil
}

// pruneLocked drops expired owners, empty routes, and then the least recently
// touched keys beyond the retention bound.
func (s *Memory) pruneLocked(now time.Time) {
	for key, route := range s.routes {
		for serverID, expiresAt := range route.owners {
			if !expiresAt.After(now) {
				delete(route.owners, serverID)
			}
		}
		if len(route.owners) == 0 {
			delete(s.routes, key)
		}
	}
	if len(s.routes) <= s.maxEntries {
		return
	}
	keys := make([]string, 0, len(s.routes))
	for key := range s.routes {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		return s.routes[keys[i]].touchedAt.Before(s.routes[keys[j]].touchedAt)
	})
	for _, key := range keys[:len(keys)-s.maxEntries] {
		delete(s.routes, key)
	}
}

// learnedResourceTTL clamps a pushed TTL: a missing or oversized value uses the
// platform default so one push cannot pin a routing entry forever.
func learnedResourceTTL(ttlMs int64) time.Duration {
	// Validate milliseconds before multiplication; oversized wire values can
	// otherwise wrap time.Duration into a short, apparently valid TTL.
	if ttlMs <= 0 || ttlMs > contracts.LearnedResourceDefaultTTL.Milliseconds() {
		return contracts.LearnedResourceDefaultTTL
	}
	return time.Duration(ttlMs) * time.Millisecond
}
