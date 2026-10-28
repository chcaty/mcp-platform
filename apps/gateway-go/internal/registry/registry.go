// Package registry manages downstream MCP server connections.
//
// Go optimizations over the Node.js implementation:
//   - sync.RWMutex instead of topologyQueue serialization: reads (request path)
//     are fully concurrent; only writes (snapshot apply, reconnect) take the
//     write lock. No more serializing every request behind a Promise chain.
//   - P2C (Power of Two Choices) for pod selection instead of pendingSelections
//     compensation. P2C picks two random pods and chooses the less loaded one,
//     which naturally spreads bursts without any bookkeeping. The Node.js Gateway
//     needed pendingSelections because least-loaded with a stale view sends an
//     entire burst to one pod; P2C avoids this by construction.
//   - HTTP/2 transport to downstream MCP servers for connection multiplexing.
package registry

import (
	"context"
	"crypto/tls"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mcp-platform/contracts"
)

// Registry manages connections to downstream MCP servers.
//
// Concurrency model: sync.RWMutex protects the servers map. Request-path
// operations (Get, List, ClientFor, RoutablePods, SelectPod) take RLock and
// run fully concurrently. Topology mutations (Reload, Remove) take Lock and
// block readers briefly. This replaces the Node.js topologyQueue which
// serialized ALL operations including reads.
type Registry struct {
	// Every topology view owns its mutation lifetime. Closing a retired view
	// must not cancel requests using a connection retained by another view.
	lifecycleMu    sync.Mutex
	lifetime       context.Context
	stopMutations  context.CancelFunc
	mutations      sync.WaitGroup
	closed         bool
	closeDone      chan struct{}
	cleanupContext context.Context
	cancelCleanup  context.CancelFunc
	// topologyMu keeps complete Install operations exclusive with route changes;
	// lifecycle admission closes before cleanup waits for those changes to exit.
	topologyMu sync.RWMutex
	routeMu    sync.Mutex
	routeLocks map[string]*routeMutation
	mu         sync.RWMutex
	servers    map[string]*serverEntry

	// Shared HTTP/2 transport for all downstream connections.
	// One TCP connection per host with multiplexed streams.
	transport http.RoundTripper

	// connectTimeout bounds one downstream `initialize` round trip
	// (MCP_CONNECT_TIMEOUT_MS). Zero means defaultConnectTimeout.
	connectTimeout time.Duration

	// requestTimeout bounds one downstream MCP request (MCP_REQUEST_TIMEOUT_MS).
	// Zero means defaultRequestTimeout. Every forwarded call goes through
	// exchange, so this single knob covers exactly what the Node Gateway had to
	// configure twice: its SDK client calls and its raw Tasks requests.
	//
	// The shared transport carries no ResponseHeaderTimeout, precisely so this
	// value is what binds: a header cap there would silently clamp every
	// `application/json` downstream (whose headers are written only when the work
	// finishes) at 30s however far the operator raised the knob. Two couplings
	// are worth knowing:
	//
	//   - exchange applies this bound to the downstream `initialize` handshake
	//     too (capabilities.go), so a value below MCP_CONNECT_TIMEOUT_MS wins and
	//     prevents connecting at all.
	//   - Resource and prompt forwarding pass the caller context through, so
	//     exchange's configurable deadline is their only downstream time cap.
	//     Tool calls and Tasks retain separate outer operation deadlines.
	requestTimeout time.Duration
}

// defaultConnectTimeout is the Node default for MCP_CONNECT_TIMEOUT_MS.
const defaultConnectTimeout = 10 * time.Second

// defaultRequestTimeout is the Node default for MCP_REQUEST_TIMEOUT_MS, which is
// also the SDK's own DEFAULT_REQUEST_TIMEOUT_MSEC. A configured value that is
// missing, non-numeric or non-positive resolves to this bound instead of
// meaning "no timeout at all".
const defaultRequestTimeout = 60 * time.Second

// Option configures a Registry.
type Option func(*Registry)

// WithConnectTimeout overrides how long a downstream connection attempt may
// take. A non-positive value is ignored.
func WithConnectTimeout(timeout time.Duration) Option {
	return func(r *Registry) {
		if timeout > 0 {
			r.connectTimeout = timeout
		}
	}
}

// WithRequestTimeout overrides how long one downstream MCP request may take. A
// non-positive value is ignored, so MCP_REQUEST_TIMEOUT_MS=0 (or a negative
// value) keeps the default bound rather than reading as "unbounded".
func WithRequestTimeout(timeout time.Duration) Option {
	return func(r *Registry) {
		if timeout > 0 {
			r.requestTimeout = timeout
		}
	}
}

// requestTimeoutOrDefault resolves the per-request bound, so a Registry built
// without the option still bounds downstream calls.
func (r *Registry) requestTimeoutOrDefault() time.Duration {
	if r.requestTimeout > 0 {
		return r.requestTimeout
	}
	return defaultRequestTimeout
}

type serverEntry struct {
	snapshot    ServerSnapshot
	connections map[string]*podConn // keyed by podID ("" for legacy single-URL)
	// order is the published replica order, used to break ties deterministically
	// when no replica is pinned. A Go map iterates randomly, so without it two
	// identical unpinned requests would land on different replicas — the Node
	// Gateway picks the first connection of its insertion-ordered Map.
	order []string
}

type podConn struct {
	podID  string
	url    string
	status ConnectionStatus
	client *http.Client

	// mu guards the handshake-derived state, which is written once the handshake
	// completes and read by the request path.
	mu             sync.RWMutex
	protocol       *contracts.McpProtocolDiagnostics
	sessionIDValue string
	retired        bool
	active         map[uint64]context.CancelFunc
	nextExchange   uint64
	idle           chan struct{}
	recoveryDone   chan struct{}
	recoveryErr    error

	// In-flight counter for P2C load balancing. Updated atomically.
	inFlight atomic.Int64
	owners   atomic.Int64

	// sharedLoad is the cluster-wide number of tasks this replica is working on,
	// as last read from the shared task store. It is what makes P2C see work
	// placed by a *sibling* Gateway or by this one before a restart; inFlight
	// alone only counts reservations this process has made. Refreshed on every
	// snapshot apply (never per request); zero when there is no shared store.
	sharedLoad atomic.Int64
}

// New creates an empty registry with HTTP/2 transport.
func New(options ...Option) *Registry {
	r := &Registry{
		servers:        make(map[string]*serverEntry),
		connectTimeout: defaultConnectTimeout,
		requestTimeout: defaultRequestTimeout,
		transport: &http.Transport{
			DialContext: (&net.Dialer{
				Timeout:   10 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ForceAttemptHTTP2:   true, // HTTP/2 multiplexing to downstream
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 10,
			IdleConnTimeout:     90 * time.Second,
			TLSHandshakeTimeout: 10 * time.Second,
			// Deliberately no ResponseHeaderTimeout (0 = none). That field is a
			// hard cap on the wait for response headers, independent of the
			// request bound, and it used to be 30s here. A downstream answering
			// `application/json` writes its headers only once the work is done,
			// so that constant failed a 90-second tool at 30s with
			// `net/http: timeout awaiting response headers` no matter how far
			// MCP_REQUEST_TIMEOUT_MS was raised — and only SSE/early-header
			// downstreams ever saw the raised bound. The Node reference had one
			// bound (AbortSignal.timeout(timeoutMs)); here the whole call is
			// already bounded twice from that same knob: http.Client.Timeout
			// (capabilities.go) and the exchange context deadline
			// (sdk_transport.go).
			ResponseHeaderTimeout: 0,
			TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		},
	}
	for _, apply := range options {
		apply(r)
	}
	return r
}

// Reload updates or creates a server entry and attempts to connect.
// Takes the write lock only during the final map update; connection
// establishment happens outside the lock.
func (r *Registry) Reload(ctx context.Context, id string, config RouteConfig) error {
	ctx, done, err := r.beginMutation(ctx)
	if err != nil {
		return err
	}
	defer done()
	config = cloneRouteConfig(config)
	r.topologyMu.RLock()
	defer r.topologyMu.RUnlock()
	unlock, err := r.lockRoute(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()
	r.mu.RLock()
	old := r.servers[id]
	r.mu.RUnlock()
	// Build new connections outside the lock.
	newConns := make(map[string]*podConn)
	order := make([]string, 0, len(config.Pods))
	var connErr error

	if config.Enabled {
		if len(config.Pods) > 0 {
			for _, pod := range config.Pods {
				if conn := reusableConnection(old, config, pod.PodID, pod.URL); conn != nil {
					newConns[pod.PodID] = conn
					order = append(order, pod.PodID)
					continue
				}
				conn := r.newPodConn(pod.PodID, pod.URL, ConnectionStatus(pod.Status))
				order = append(order, pod.PodID)
				if err := r.initializeMCP(ctx, conn, config); err != nil {
					conn.status = ConnectionError
					slog.Warn("failed to connect to pod",
						"server", id, "pod", pod.PodID, "error", err)
				}
				newConns[pod.PodID] = conn
			}
		} else if config.URL != "" {
			conn := reusableConnection(old, config, "", config.URL)
			order = append(order, "")
			if conn == nil {
				conn = r.newPodConn("", config.URL, "ready")
				if err := r.initializeMCP(ctx, conn, config); err != nil {
					conn.status = ConnectionError
					connErr = err
				}
			}
			newConns[""] = conn
		}
	}

	// Cancellation before publication leaves the old route intact and retires
	// only connections newly established by this abandoned reload.
	if err := ctx.Err(); err != nil {
		var retained map[string]*podConn
		if old != nil {
			retained = old.connections
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 2*sessionCleanupTimeout)
		r.retireConnections(cleanup, &serverEntry{snapshot: ServerSnapshot{Config: config}, connections: newConns}, retained)
		cancel()
		return err
	}
	// Now take the write lock to swap in the new state.
	r.mu.Lock()
	entry := &serverEntry{}
	r.servers[id] = entry

	entry.snapshot.ID = id
	entry.snapshot.Config = config
	entry.snapshot.Autoscaling = config.Autoscaling
	entry.snapshot.Tools = nil
	entry.snapshot.Resources = nil
	entry.snapshot.ResourceTemplates = nil
	entry.snapshot.Prompts = nil
	entry.snapshot.Protocol = nil
	entry.connections = newConns
	entry.order = order
	// The default connection's handshake represents the server: every replica is
	// the same build, and the tasks extension is declared once per snapshot.
	if conn := newConns[""]; conn != nil {
		entry.snapshot.Protocol = conn.protocolSnapshot()
	} else {
		for _, conn := range newConns {
			if conn.status.Alive() {
				entry.snapshot.Protocol = conn.protocolSnapshot()
				break
			}
		}
	}

	// Determine aggregate status.
	if !config.Enabled {
		entry.snapshot.Status = StatusDisabled
	} else if len(newConns) == 0 {
		entry.snapshot.Status = StatusError
		entry.snapshot.Error = "no address configured"
	} else {
		connected := false
		for _, conn := range newConns {
			if conn.status.Alive() {
				connected = true
				break
			}
		}
		if connected {
			entry.snapshot.Status = StatusConnected
		} else {
			entry.snapshot.Status = StatusError
			entry.snapshot.Error = "all replicas unreachable"
		}
	}

	// Update pod snapshot.
	entry.snapshot.Pods = make([]PodConnection, 0, len(newConns))
	for _, conn := range newConns {
		entry.snapshot.Pods = append(entry.snapshot.Pods, PodConnection{
			PodID:  conn.podID,
			URL:    conn.url,
			Status: entry.connectionStatus(conn),
		})
	}

	r.mu.Unlock()
	cleanupCtx, cancelCleanup := context.WithTimeout(ctx, 2*sessionCleanupTimeout)
	r.retireConnections(cleanupCtx, old, newConns)
	cancelCleanup()

	// Discover capabilities outside the lock (uses RLock internally).
	if entry.snapshot.Status == StatusConnected {
		r.discoverCapabilities(ctx, id, config)
	}

	return connErr
}

// Remove disconnects and removes a server.
func (r *Registry) Remove(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*sessionCleanupTimeout)
	defer cancel()
	r.RemoveContext(ctx, id)
}

// RemoveContext bounds retirement by the caller lifecycle.
func (r *Registry) RemoveContext(ctx context.Context, id string) {
	ctx, done, err := r.beginMutation(ctx)
	if err != nil {
		return
	}
	defer done()
	r.topologyMu.RLock()
	defer r.topologyMu.RUnlock()
	unlock, err := r.lockRoute(ctx, id)
	if err != nil {
		return
	}
	defer unlock()
	r.mu.Lock()
	old := r.servers[id]
	delete(r.servers, id)
	r.mu.Unlock()
	r.retireConnections(ctx, old, nil)
}

// Get returns the current snapshot of a server. Nested descriptors and config
// are read-only views owned by the registry; callers must not mutate them.
// Keeping this read path shallow avoids cloning all tool schemas per request.
func (r *Registry) Get(id string) *ServerSnapshot {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.servers[id]
	if !ok {
		return nil
	}
	snap := entry.snapshot
	return &snap
}

// List returns read-only snapshots of all registered servers. RLock only.
func (r *Registry) List() []ServerSnapshot {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]ServerSnapshot, 0, len(r.servers))
	for _, entry := range r.servers {
		result = append(result, entry.snapshot)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}

// CloseAll disconnects all servers.
func (r *Registry) CloseAll() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*sessionCleanupTimeout)
	defer cancel()
	_ = r.CloseAllContext(ctx)
}
