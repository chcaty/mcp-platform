package registry

import (
	"context"
	"maps"
	"slices"
)

// Fork owns an independent topology generation while sharing unchanged sessions.
// Session ownership, not topology membership in another generation, determines
// when a connection can be retired.
func (r *Registry) Fork() *Registry {
	r.lifecycleMu.Lock()
	defer r.lifecycleMu.Unlock()
	if r.closed {
		view := r.newView(make(map[string]*serverEntry))
		_ = view.CloseAllContext(context.Background())
		return view
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.newView(cloneEntries(r.servers))
}

func (r *Registry) newView(servers map[string]*serverEntry) *Registry {
	return &Registry{servers: servers, transport: r.transport, connectTimeout: r.connectTimeout, requestTimeout: r.requestTimeout}
}
func cloneEntries(source map[string]*serverEntry) map[string]*serverEntry {
	result := make(map[string]*serverEntry, len(source))
	for id, entry := range source {
		clone := *entry
		clone.connections = maps.Clone(entry.connections)
		clone.order = slices.Clone(entry.order)
		for _, conn := range clone.connections {
			conn.retainOwner()
		}
		result[id] = &clone
	}
	return result
}
func (c *podConn) retainOwner() {
	for {
		old := c.owners.Load()
		next := old + 1
		if old == 0 {
			next = 2
		}
		if c.owners.CompareAndSwap(old, next) {
			return
		}
	}
}

// Install publishes a complete prepared view. The returned registry owns the
// displaced view and must be closed outside the caller's publication lock.
// A closed target or candidate is rejected without transferring ownership; the
// returned empty view is still safe for the caller to discard.
func (r *Registry) Install(candidate *Registry) *Registry {
	ctx, done, err := r.beginMutation(context.Background())
	if err != nil {
		return r.newView(make(map[string]*serverEntry))
	}
	defer done()
	candidate.lifecycleMu.Lock()
	if candidate.closed {
		candidate.lifecycleMu.Unlock()
		return r.newView(make(map[string]*serverEntry))
	}
	candidate.mu.RLock()
	next := cloneEntries(candidate.servers)
	candidate.mu.RUnlock()
	candidate.lifecycleMu.Unlock()
	r.topologyMu.Lock()
	defer r.topologyMu.Unlock()
	if ctx.Err() != nil {
		unused := r.newView(next)
		_ = unused.CloseAllContext(context.Background())
		return r.newView(make(map[string]*serverEntry))
	}
	r.mu.Lock()
	previous := r.servers
	r.servers = next
	r.mu.Unlock()
	return r.newView(previous)
}

// TotalInFlight deduplicates shared connections across overlapping generations.
func TotalInFlight(registries []*Registry, serverID string) int {
	seen := map[*podConn]bool{}
	total := int64(0)
	for _, r := range registries {
		r.mu.RLock()
		entry := r.servers[serverID]
		if entry != nil {
			for _, conn := range entry.connections {
				if !seen[conn] {
					seen[conn] = true
					total += conn.inFlight.Load()
				}
			}
		}
		r.mu.RUnlock()
	}
	return int(total)
}

func (e *serverEntry) connectionStatus(conn *podConn) ConnectionStatus {
	if !conn.status.Alive() {
		return conn.status
	}
	for _, pod := range e.snapshot.Config.Pods {
		if pod.PodID == conn.podID {
			if pod.Status == "" {
				return ConnectionReady
			}
			return ConnectionStatus(pod.Status)
		}
	}
	return conn.status
}

// Discard is explicit at candidate failure sites: only this view's references
// are released, so live generations keep their negotiated sessions.
func (r *Registry) Discard(ctx context.Context) { _ = r.CloseAllContext(ctx) }
