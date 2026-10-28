// Package work dispatches runnable persisted records on the single-writer
// Manager. It never treats an in-memory enqueue as the durable source of work.
package work

import (
	"context"
	"maps"
	"sort"
	"sync"

	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

// Pending retains only runnable ids and their ordering keys. Records and secret
// references remain in the store. Both supported backends publish commit hooks;
// custom stores without hooks fall back to a fresh projection on each dispatch.
type Pending struct {
	mu                sync.Mutex
	ready, observable bool
	generation        uint64
	items             map[string]string
	changed           chan struct{}
	load              func(context.Context) (map[string]string, error)
	unsubscribe       func()
	closeOnce         sync.Once
}

// Track subscribes before initialization so no commit can be lost between the
// initial snapshot and incremental indexing. rank returns an ordering key and
// whether this record is runnable. Its callback must obey store observer rules.
func Track[T, E any](store statestore.Store[T], collection string, records func(T) map[string]E, rank func(E) (string, bool)) *Pending {
	p := &Pending{changed: make(chan struct{}, 1)}
	selectItems := func(document T) map[string]string {
		items := make(map[string]string)
		for id, item := range records(document) {
			if key, ok := rank(item); ok {
				items[id] = key
			}
		}
		return items
	}
	p.load = func(ctx context.Context) (map[string]string, error) {
		return statestore.ReadProjection(ctx, store, selectItems)
	}
	p.unsubscribe, p.observable = statestore.ObserveChanges(store, func(change statestore.Change[T]) {
		if change.Collection != "" && change.Collection != collection {
			return
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		p.generation++
		if !p.ready {
			return
		}
		changed := false
		if change.Collection == "" {
			next := selectItems(change.After)
			changed = !maps.Equal(p.items, next)
			p.items = next
		} else {
			previous, existed := p.items[change.ID]
			item, present := records(change.After)[change.ID]
			key, eligible := "", false
			if present {
				key, eligible = rank(item)
			}
			changed = existed != eligible || eligible && previous != key
			if eligible {
				p.items[change.ID] = key
			} else {
				delete(p.items, change.ID)
			}
		}
		if changed {
			select {
			case p.changed <- struct{}{}:
			default:
			}
		}
	})
	return p
}

// IDs returns a detached, deterministically ordered set. Only initialization (or
// an unsupported store) scans history; subsequent retries copy runnable ids.
func (p *Pending) IDs(ctx context.Context) ([]string, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p.mu.Lock()
		if p.ready && p.observable {
			items := maps.Clone(p.items)
			p.mu.Unlock()
			return orderedIDs(items), nil
		}
		generation := p.generation
		p.mu.Unlock()
		items, err := p.load(ctx)
		if err != nil {
			return nil, err
		}
		p.mu.Lock()
		if p.observable && generation != p.generation {
			p.mu.Unlock()
			continue
		}
		if p.observable {
			p.items = maps.Clone(items)
			p.ready = true
		}
		p.mu.Unlock()
		return orderedIDs(items), nil
	}
}

func orderedIDs(items map[string]string) []string {
	ids := make([]string, 0, len(items))
	for id := range items {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		if items[ids[i]] != items[ids[j]] {
			return items[ids[i]] < items[ids[j]]
		}
		return ids[i] < ids[j]
	})
	return ids
}

func (p *Pending) Changed() <-chan struct{} { return p.changed }
func (p *Pending) Close()                   { p.closeOnce.Do(p.unsubscribe) }
