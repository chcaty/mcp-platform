package gatewayregistry

import (
	"net/http"
	"sync"
	"time"

	"github.com/mcp-platform/manager/internal/gatewaystate"
	"github.com/mcp-platform/manager/internal/mcpclient"
)

// DefaultReconnectBackoff is the capability re-probe schedule used when none is
// configured; the last value repeats.
var DefaultReconnectBackoff = []time.Duration{
	1 * time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second,
}

// RegistryOptions configures the Manager-side MCP client registry.
type RegistryOptions struct {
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
	// HTTPClient overrides the default client used for the control-status probe.
	HTTPClient *http.Client
}

type registryEntry struct {
	snapshot ServerSnapshot
	client   *mcpclient.Client
}

// Registry is the Manager-side MCP client registry. Its only target is the
// Gateway's standard MCP endpoint; the Manager never opens a connection to a
// downstream MCP server.
type Registry struct {
	options RegistryOptions

	mu        sync.RWMutex
	entries   map[string]*registryEntry
	listeners map[int]func()
	nextID    int

	timers   map[string]*time.Timer
	attempts map[string]int

	// gate serialises the connect/disconnect work of one route.
	gate sync.Mutex
}

// NewRegistry creates an empty registry.
func NewRegistry(options RegistryOptions) *Registry {
	if len(options.ReconnectBackoff) == 0 {
		options.ReconnectBackoff = DefaultReconnectBackoff
	}
	if options.ApplyTimeout <= 0 {
		options.ApplyTimeout = 15 * time.Second
	}
	return &Registry{
		options:   options,
		entries:   make(map[string]*registryEntry),
		listeners: make(map[int]func()),
		timers:    make(map[string]*time.Timer),
		attempts:  make(map[string]int),
	}
}

// Get returns a copy of one route's snapshot.
func (r *Registry) Get(id string) (*ServerSnapshot, bool) {
	r.mu.RLock()
	entry, ok := r.entries[id]
	if !ok {
		r.mu.RUnlock()
		return nil, false
	}
	snapshot := gatewaystate.CloneSnapshot(entry.snapshot)
	r.mu.RUnlock()
	return &snapshot, true
}

// List returns every route snapshot, in unspecified order.
func (r *Registry) List() []ServerSnapshot {
	r.mu.RLock()
	defer r.mu.RUnlock()
	snapshots := make([]ServerSnapshot, 0, len(r.entries))
	for _, entry := range r.entries {
		snapshots = append(snapshots, gatewaystate.CloneSnapshot(entry.snapshot))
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

func (r *Registry) store(entry *registryEntry) {
	owned := *entry
	owned.snapshot = gatewaystate.CloneSnapshot(entry.snapshot)
	r.mu.Lock()
	r.entries[owned.snapshot.ID] = &owned
	r.mu.Unlock()
}

func (r *Registry) closeEntry(id string) {
	r.mu.Lock()
	entry := r.entries[id]
	r.mu.Unlock()
	if entry != nil && entry.client != nil {
		_ = entry.client.Close()
	}
}

func (r *Registry) finish(entry *registryEntry) *ServerSnapshot {
	r.notify()
	snapshot := gatewaystate.CloneSnapshot(entry.snapshot)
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
