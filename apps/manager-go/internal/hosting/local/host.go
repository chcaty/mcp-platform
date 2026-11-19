package local

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/mcp-platform/contracts"
	localprocess "github.com/mcp-platform/manager/internal/hosting/local/process"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	mcpsource "github.com/mcp-platform/manager/internal/source"
	configstore "github.com/mcp-platform/manager/internal/storage/config"
	"golang.org/x/sync/semaphore"
)

// Supervisor reconciles locally hosted MCP processes for a source host.
//
// It is an interface so the host's own bookkeeping (which services are
// registered, when the registry is synchronized, what the Console can read) is
// testable without spawning processes.
type Supervisor interface {
	Reconcile(ctx context.Context, sources []localprocess.Source) ([]localprocess.Source, error)
	ReconcileError(serviceID string) error
}

// Registry registers and drops the servers a local source host publishes.
//
// It is the narrow port the host needs, so its bookkeeping is testable without a
// live Gateway connection: *Registry satisfies it in production.
type Registry interface {
	Reload(ctx context.Context, id string, config contracts.McpServerConfig) (*mcpstate.ServerSnapshot, error)
	Remove(ctx context.Context, id string) error
}

// Options configures local source hosting.
type Options struct {
	// Directory is the sources root (MCP_SOURCES_DIR).
	Directory string
	// Watch selects source changes; WatchInterval configures polling cadence.
	Watch         mcpsource.LocalWatchOptions
	WatchInterval time.Duration
	// Supervisor reconciles the processes for discovered services.
	Supervisor Supervisor
	// Registry is the Manager's own runtime registry: it is what makes a local
	// service appear in /api/servers and what the Console's status view reads.
	Registry Registry
	// Config is the platform configuration. A service the operator configured by
	// hand wins over the discovered one, and a discovered service is never
	// registered when the same id is configured explicitly.
	Config *configstore.Store
	// Overrides are the Console-managed environment overrides per service id.
	Overrides *localprocess.ConfigStore
	// Publish republishes the route snapshot.
	Publish func(ctx context.Context) error
	// RefreshCatalog refreshes the derived service catalog.
	RefreshCatalog func() error
	// OnSynced is called after the supervisor reconciles the desired configs,
	// so a caller can expose them (the Console's runtime-config view).
	OnSynced func(sources map[string]mcpsource.LocalService, configs map[string]contracts.McpServerConfig)
}

// Host discovers local source MCPs, supervises them and publishes
// them.
//
// It mirrors the local-hosting path of the removed apps/manager/src/main.ts: discovery,
// `reconcileLocalServices`, `synchronizeRegistry` and the source watcher. Without
// it nothing in the Manager ever started a local service, and `/api/capabilities`
// promised a supervisor that did not exist.
type Host struct {
	skills        skillCache
	directory     string
	watch         mcpsource.LocalWatchOptions
	watchInterval time.Duration
	supervisor    Supervisor
	registry      Registry
	config        *configstore.Store
	overrides     *localprocess.ConfigStore
	publishMu     sync.RWMutex
	publish       func(ctx context.Context) error
	refresh       func() error
	onSynced      func(map[string]mcpsource.LocalService, map[string]contracts.McpServerConfig)

	mu sync.RWMutex
	// sources is the last discovered set, and configs the last reconciled ones.
	// The Console's runtime-config view reads them, and the next reconcile diffs
	// against the previous ids to know which registrations to drop.
	sources map[string]mcpsource.LocalService
	configs map[string]contracts.McpServerConfig
	// registered tracks successful local registry writes, so failed removals
	// remain eligible for retry after the desired configs have changed.
	registered map[string]registration
	// generations identify actual running children, including restarts that keep
	// the same URL. They share mu with configs so route snapshots stay consistent.
	generations map[string]string

	// reconcileGate serializes reconciles: a watcher tick and an API call must not
	// interleave and leave the registry describing a set that no longer runs.
	reconcileGate *semaphore.Weighted
	lifetime      context.Context
	cancel        context.CancelFunc
	stopOnce      sync.Once
	stopDone      chan struct{}
	// loopDone is installed under mu before the background reconciler starts.
	loopDone <-chan struct{}
	// localErrors records failures this host detected before the supervisor was
	// reached (an unresolvable environment secret, for instance).
	localErrors map[string]error
	// discoveryFailure includes invalid new sources whose ids are not yet known.
	discoveryFailure error
}

type registration struct {
	config     contracts.McpServerConfig
	generation string
}

// New creates a source host.
func New(options Options) *Host {
	lifetime, cancel := context.WithCancel(context.Background())
	return &Host{
		directory:     strings.TrimSpace(options.Directory),
		watch:         options.Watch,
		watchInterval: options.WatchInterval,
		supervisor:    options.Supervisor,
		registry:      options.Registry,
		config:        options.Config,
		overrides:     options.Overrides,
		publish:       options.Publish,
		refresh:       options.RefreshCatalog,
		onSynced:      options.OnSynced,
		sources:       map[string]mcpsource.LocalService{},
		configs:       map[string]contracts.McpServerConfig{},
		registered:    map[string]registration{},
		generations:   map[string]string{},
		reconcileGate: semaphore.NewWeighted(1),
		lifetime:      lifetime,
		cancel:        cancel,
		stopDone:      make(chan struct{}),
		localErrors:   map[string]error{},
	}
}

// SetPublisher installs the route publisher. It is a setter because the host is
// built before the control plane it publishes through.
func (h *Host) SetPublisher(publish func(ctx context.Context) error) {
	h.publishMu.Lock()
	defer h.publishMu.Unlock()
	h.publish = publish
}

// SetCatalogRefresh installs the derived-catalog refresh.
func (h *Host) SetCatalogRefresh(refresh func() error) {
	h.publishMu.Lock()
	defer h.publishMu.Unlock()
	h.refresh = refresh
}

// Directory returns the configured sources root.
func (h *Host) Directory() string { return h.directory }

// publisher and catalogRefresh read the installed hooks under the lock.
func (h *Host) publisher() func(context.Context) error {
	h.publishMu.RLock()
	defer h.publishMu.RUnlock()
	return h.publish
}

func (h *Host) catalogRefresh() func() error {
	h.publishMu.RLock()
	defer h.publishMu.RUnlock()
	return h.refresh
}
