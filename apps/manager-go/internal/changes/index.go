// Package changes maintains process-local, scoped invalidation versions. It
// carries no business records and is not a durable event queue: reconnecting
// readers must resynchronize their authorized data.
package changes

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"sync"
)

type Scope struct{ Repository, MCP string }

type Revision struct {
	Value     string
	Changed   <-chan struct{}
	Available bool
}

type repository struct {
	versions map[string]uint64
	changed  chan struct{}
}

// Index coalesces arbitrary writes into one revision per repository/MCP. Its
// zero value is usable; Track sets availability for observable storage.
type Index struct {
	mu            sync.Mutex
	repositories  map[string]*repository
	available     bool
	globalChanged chan struct{}
	generation    uint64
}

func (index *Index) entry(id string) *repository {
	if index.repositories == nil {
		index.repositories = make(map[string]*repository)
	}
	entry := index.repositories[id]
	if entry == nil {
		entry = &repository{versions: make(map[string]uint64), changed: make(chan struct{})}
		index.repositories[id] = entry
	}
	return entry
}

func (index *Index) notify(scopes ...Scope) {
	index.mu.Lock()
	defer index.mu.Unlock()
	seen := make(map[Scope]bool, len(scopes))
	for _, scope := range scopes {
		if scope.Repository == "" || seen[scope] {
			continue
		}
		seen[scope] = true
		entry := index.entry(scope.Repository)
		entry.versions[scope.MCP]++
		close(entry.changed)
		entry.changed = make(chan struct{})
	}
	if len(seen) > 0 {
		index.generation++
		if index.globalChanged != nil {
			close(index.globalChanged)
		}
		index.globalChanged = make(chan struct{})
	}
}

// WatchAll is an internal catalog wake-up signal. Its version is unscoped;
// callers must compare their authorized projection before notifying a client.
func (index *Index) WatchAll() Revision {
	if index == nil {
		return Revision{}
	}
	index.mu.Lock()
	defer index.mu.Unlock()
	if index.globalChanged == nil {
		index.globalChanged = make(chan struct{})
	}
	return Revision{Value: fmt.Sprint(index.generation), Changed: index.globalChanged, Available: index.available}
}

// Watch captures a version and its wake-up channel under one lock. A foreign
// MCP may wake a reader but cannot change its visible version or disclose a
// global mutation count. There is no subscriber goroutine or buffered log.
func (index *Index) Watch(repoID string, allow func(string) bool) Revision {
	if index == nil {
		return Revision{}
	}
	index.mu.Lock()
	entry := index.entry(repoID)
	changed, available := entry.changed, index.available
	versions := make(map[string]uint64)
	for id, value := range entry.versions {
		if allow == nil || allow(id) {
			versions[id] = value
		}
	}
	index.mu.Unlock()
	ids := make([]string, 0, len(versions))
	for id := range versions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	hash := sha256.New()
	for _, id := range ids {
		fmt.Fprintf(hash, "%d:%s:%d;", len(id), id, versions[id])
	}
	return Revision{Value: hex.EncodeToString(hash.Sum(nil)), Changed: changed, Available: available}
}
