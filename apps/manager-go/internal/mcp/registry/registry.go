// Package registry manages Manager connections to MCP services through the Gateway.
package registry

import (
	"context"
	"net/http"
	"sync"
	"time"

	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
)

// DefaultReconnectBackoff is the capability re-probe schedule used when none is
// configured; the last value repeats.
var DefaultReconnectBackoff = []time.Duration{
	1 * time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second,
}

// Options configures the Manager-side MCP client registry.
type Options struct {
	// GatewayBaseURL is the Gateway origin, e.g. http://gateway:8090.
	GatewayBaseURL string
	// BearerToken authenticates the Manager to the Gateway's MCP endpoint.
	BearerToken string
	// ControlToken is sent as the control-plane credential when the Gateway
	// requires one for route discovery.
	ControlToken string
	// ReconnectBackoff is the capability re-probe schedule; the last value
	// repeats. Defaults to 1s, 2s, 4s, 8s, 15s.
	ReconnectBackoff []time.Duration
	// ApplyTimeout bounds WaitForRevision. Zero means 15s.
	ApplyTimeout time.Duration
	// RevisionTargets resolves the ready replicas of a Kubernetes Gateway
	// Service, keyed by Pod UID. Nil probes GatewayBaseURL directly.
	RevisionTargets func(context.Context) (map[string]string, error)
	// HTTPClient overrides the default client used for the control-status probe.
	HTTPClient *http.Client
}

type registryEntry struct {
	snapshot mcpstate.ServerSnapshot
	client   *mcpclient.Client
}

type routeGate struct {
	token chan struct{}
	refs  int
}

// Registry is the Manager-side MCP client registry. Its only target is the
// Gateway's standard MCP endpoint; the Manager never opens a connection to a
// downstream MCP server.
type Registry struct {
	options Options

	mu        sync.RWMutex
	entries   map[string]*registryEntry
	listeners map[int]func()
	nextID    int

	timers         map[string]*time.Timer
	attempts       map[string]int
	generations    map[string]uint64
	nextGeneration uint64
	gates          map[string]*routeGate
	closed         bool
	lifetime       context.Context
	cancel         context.CancelFunc
	operations     sync.WaitGroup
	closeDone      chan struct{}
}

// New creates an empty registry.
func New(options Options) *Registry {
	if len(options.ReconnectBackoff) == 0 {
		options.ReconnectBackoff = DefaultReconnectBackoff
	}
	if options.ApplyTimeout <= 0 {
		options.ApplyTimeout = 15 * time.Second
	}
	lifetime, cancel := context.WithCancel(context.Background())
	return &Registry{
		options:     options,
		entries:     make(map[string]*registryEntry),
		listeners:   make(map[int]func()),
		timers:      make(map[string]*time.Timer),
		attempts:    make(map[string]int),
		generations: make(map[string]uint64),
		gates:       make(map[string]*routeGate),
		lifetime:    lifetime,
		cancel:      cancel,
		closeDone:   make(chan struct{}),
	}
}

// Get returns a copy of one route's snapshot.
func (r *Registry) Get(id string) (*mcpstate.ServerSnapshot, bool) {
	r.mu.RLock()
	entry, ok := r.entries[id]
	if !ok {
		r.mu.RUnlock()
		return nil, false
	}
	snapshot := mcpstate.CloneSnapshot(entry.snapshot)
	r.mu.RUnlock()
	return &snapshot, true
}

// List returns every route snapshot, in unspecified order.
func (r *Registry) List() []mcpstate.ServerSnapshot {
	r.mu.RLock()
	defer r.mu.RUnlock()
	snapshots := make([]mcpstate.ServerSnapshot, 0, len(r.entries))
	for _, entry := range r.entries {
		snapshots = append(snapshots, mcpstate.CloneSnapshot(entry.snapshot))
	}
	return snapshots
}

// Subscribe registers a change listener and returns an unsubscribe function.
func (r *Registry) Subscribe(listener func()) func() {
	r.mu.Lock()
	id := r.nextID
	r.nextID++
	r.listeners[id] = listener
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		delete(r.listeners, id)
		r.mu.Unlock()
	}
}

func (r *Registry) store(entry *registryEntry) bool {
	owned := *entry
	owned.snapshot = mcpstate.CloneSnapshot(entry.snapshot)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return false
	}
	r.entries[owned.snapshot.ID] = &owned
	return true
}

func (r *Registry) closeEntry(id string) {
	r.mu.Lock()
	entry := r.entries[id]
	r.mu.Unlock()
	if entry != nil && entry.client != nil {
		_ = entry.client.Close()
	}
}

func (r *Registry) finish(entry *registryEntry) *mcpstate.ServerSnapshot {
	r.notify()
	snapshot := mcpstate.CloneSnapshot(entry.snapshot)
	return &snapshot
}

func (r *Registry) notify() {
	r.mu.RLock()
	listeners := make([]func(), 0, len(r.listeners))
	for _, listener := range r.listeners {
		listeners = append(listeners, listener)
	}
	r.mu.RUnlock()
	for _, listener := range listeners {
		listener()
	}
}

// lockRoute orders connection changes for one route without delaying unrelated
// routes. Waiting honors the caller's context, and idle gates are discarded.
func (r *Registry) lockRoute(ctx context.Context, id string) (func(), error) {
	r.mu.Lock()
	gate := r.gates[id]
	if gate == nil {
		gate = &routeGate{token: make(chan struct{}, 1)}
		r.gates[id] = gate
	}
	gate.refs++
	r.mu.Unlock()
	releaseRef := func() {
		r.mu.Lock()
		gate.refs--
		if gate.refs == 0 {
			delete(r.gates, id)
		}
		r.mu.Unlock()
	}
	if err := ctx.Err(); err != nil {
		releaseRef()
		return nil, err
	}
	select {
	case gate.token <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-gate.token; releaseRef() }) }, nil
	case <-ctx.Done():
		releaseRef()
		return nil, ctx.Err()
	}
}
