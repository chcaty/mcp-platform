// Package node assembles and runs the Gateway data plane.
package node

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/identity"
	"github.com/mcp-platform/gateway/internal/admission"
	"github.com/mcp-platform/gateway/internal/audit"
	"github.com/mcp-platform/gateway/internal/config"
	"github.com/mcp-platform/gateway/internal/control"
	"github.com/mcp-platform/gateway/internal/gateway"
	"github.com/mcp-platform/gateway/internal/ratelimit"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/gateway/internal/routing"
	"github.com/mcp-platform/gateway/internal/store"
)

// Node is the top-level Gateway data-plane process.
type Node struct {
	policyIdentity    control.PolicyIdentity
	owner             *Node
	published         *routingGeneration
	generations       map[*routingGeneration]struct{}
	generationWG      sync.WaitGroup
	retirementContext context.Context
	retirementCancel  context.CancelFunc
	closing           bool
	draining          bool
	cfg               *config.Config
	controlClient     *control.Client
	reg               *registry.Registry
	authenticator     *identity.Authenticator
	jwks              *identity.JWKSClient
	gatewayHandler    *gateway.Handler
	auditWriter       *audit.Writer
	limiter           *ratelimit.Limiter
	admissionCtrl     *admission.Controller
	// serverLoads caches each server's task backlog for admission. A background
	// worker refreshes it independently of snapshots, never per request.
	serverLoads   map[string]int
	downloadProxy *routing.DownloadProxy
	tasks         store.TaskStore
	taskTokens    *routing.TokenCodec
	learned       store.LearnedResourceStore

	snapshotMu           sync.Mutex
	loadMu               sync.Mutex
	podLoadMu            sync.Mutex
	taskChanges          chan struct{}
	taskListenActive     atomic.Int64
	taskListenReads      atomic.Uint64
	taskListenReadErrors atomic.Uint64
	taskListenRejected   atomic.Uint64
	taskListenStop       chan struct{}
	taskListenPolicyStop chan struct{}
	maintenanceCancel    context.CancelFunc
	maintenanceDone      <-chan struct{}
	taskLoadUpdatedAt    time.Time
	taskLoadError        string
	mu                   sync.RWMutex
	document             *contracts.RoutesDocument
	taskOrphans          map[string]time.Time // serverID → first-seen-missing time
	taskCleanupBacklog   bool
	taskCleanupError     string
	taskCleanupUpdatedAt time.Time
	controlCancel        context.CancelFunc
	// replicaRiskSignature suppresses repeated unchanged replica-risk warnings.
	replicaRiskSignature string
	applyingSnapshot     bool

	server       *http.Server
	serveErr     chan error
	orphanCancel context.CancelFunc
	orphanDone   <-chan struct{}
}

// New creates a Gateway node from configuration.
func New(cfg *config.Config) (*Node, error) {
	auditWriter, err := newAuditWriter(cfg)
	if err != nil {
		return nil, fmt.Errorf("init audit writer: %w", err)
	}

	var limiter *ratelimit.Limiter
	if cfg.RateLimitEnabled {
		limiter = ratelimit.New(cfg.RateLimitWindow, cfg.RateLimitMaxReqs)
	}

	admissionCfg := admission.Config{
		Mode:                  admission.Mode(cfg.AdmissionMode),
		MaxInFlightPerReplica: cfg.AdmissionMaxInFlight,
		CeilingMultiplier:     cfg.AdmissionCeilingMultiplier,
		SyncWait:              time.Duration(cfg.AdmissionSyncWaitMs) * time.Millisecond,
		MaxQueue:              cfg.AdmissionMaxQueue,
		RetryAfter:            time.Duration(cfg.AdmissionRetryAfterMs) * time.Millisecond,
	}
	if admissionCfg.Mode != admission.ModeOff {
		slog.Info("admission control is enabled", "mode", cfg.AdmissionMode,
			"maxInFlightPerReplica", cfg.AdmissionMaxInFlight, "ceilingMultiplier", cfg.AdmissionCeilingMultiplier,
			"syncWaitMs", cfg.AdmissionSyncWaitMs, "maxQueue", cfg.AdmissionMaxQueue,
			"retryAfterMs", cfg.AdmissionRetryAfterMs)
	}

	retirementContext, retirementCancel := context.WithCancel(context.Background())
	n := &Node{
		generations: make(map[*routingGeneration]struct{}), retirementContext: retirementContext, retirementCancel: retirementCancel,
		cfg: cfg,
		reg: registry.New(
			registry.WithConnectTimeout(cfg.ConnectTimeout),
			registry.WithRequestTimeout(cfg.RequestTimeout),
		),
		auditWriter:    auditWriter,
		limiter:        limiter,
		admissionCtrl:  admission.New(admissionCfg),
		downloadProxy:  routing.NewDownloadProxy(cfg.DownloadKeys()),
		taskTokens:     routing.NewTokenCodec(cfg.TaskKeys()),
		taskOrphans:    make(map[string]time.Time),
		serverLoads:    make(map[string]int),
		taskChanges:    make(chan struct{}, 1),
		taskListenStop: make(chan struct{}),
	}

	// Initialize task store.
	if cfg.TaskStoreEnabled && cfg.DatabaseURL != "" {
		connectTimeout := cfg.ConnectTimeout
		if connectTimeout <= 0 {
			connectTimeout = 5 * time.Second
		}
		initCtx, cancel := context.WithTimeout(context.Background(), connectTimeout)
		ts, err := store.NewPostgresTaskStore(initCtx, cfg.DatabaseURL, cfg.TaskTable, cfg.TaskEnsureSchema)
		cancel()
		if err != nil {
			_ = auditWriter.Close()
			return nil, fmt.Errorf("init task store: %w", err)
		}
		n.tasks = ts
		slog.Info("task state shared through PostgreSQL", "ttl", cfg.TaskTTL)
	} else if cfg.TaskStoreEnabled {
		n.tasks = store.NewMemoryTaskStore()
		slog.Warn("task store is in-memory: legacy task tokens need the original Gateway's record and task counts are not shared across Gateways")
	}

	// Dynamic resource ownership. A shared database is authoritative for a
	// multi-replica Gateway; without one the mapping is mirrored through the
	// Manager, which needs no extra infrastructure. Either way the node-local
	// cache is always present, so routing keeps working during an outage.
	n.learned = newLearnedResourceStore(cfg)

	n.controlClient = control.NewClient(
		cfg.ControlAddress,
		cfg.LKGPath,
		cfg.InstanceID,
		cfg.ManagerToken,
		cfg.PollInterval,
	)

	// One JWKS client per process. `applySnapshot` rebuilds the authenticator
	// whenever the Manager publishes a new claim mapping, and a fresh client each
	// time would refetch the key set on every poll.
	if cfg.KeycloakJWKSURI != "" {
		n.jwks = identity.NewJWKSClient(identity.JWKSOptions{URI: cfg.KeycloakJWKSURI})
	}

	return n, nil
}

// Start begins serving on the configured port.
func (n *Node) Start(ctx context.Context) error {
	// Defaults are only the bootstrap: a restored or streamed snapshot must
	// replace them, never be overwritten by startup after subscription begins.
	n.mu.Lock()
	if err := n.buildAuthenticator(nil); err != nil {
		n.mu.Unlock()
		return fmt.Errorf("build authenticator: %w", err)
	}
	n.gatewayHandler = n.buildGatewayHandler()
	n.mu.Unlock()
	listener, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", n.cfg.Port))
	if err != nil {
		return fmt.Errorf("listen for Gateway: %w", err)
	}
	controlCtx, controlCancel := context.WithCancel(ctx)
	n.controlCancel = controlCancel
	if err := n.controlClient.Start(controlCtx, func(doc *contracts.RoutesDocument) error { return n.applySnapshotContext(controlCtx, doc) }); err != nil {
		controlCancel()
		_ = listener.Close()
		return fmt.Errorf("start control client: %w", err)
	}

	// Create HTTP server.
	addr := fmt.Sprintf("0.0.0.0:%d", n.cfg.Port)
	n.server = &http.Server{
		Addr:         addr,
		Handler:      n.handler(),
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 10 * time.Minute, // MCP calls can be long-running
		IdleTimeout:  120 * time.Second,
		BaseContext:  func(_ net.Listener) context.Context { return ctx },
	}
	n.serveErr = make(chan error, 1)

	n.startOrphanSweep(ctx)

	n.startMaintenance(ctx)

	slog.Info("MCP gateway listening", "addr", addr, "control", n.cfg.ControlAddress)

	go func() {
		if err := n.server.Serve(listener); err != http.ErrServerClosed {
			slog.Error("HTTP server error", "error", err)
			n.serveErr <- err
		}
	}()

	return nil
}

// ServeErrors reports an unexpected listener failure to the process loop.
func (n *Node) ServeErrors() <-chan error { return n.serveErr }

// Drain marks the replica unready while it keeps serving, then waits for the
// configured delay so endpoint removal can propagate before the listener
// closes. http.Server.Shutdown stops accepting connections immediately, so a
// request that reaches the pod between SIGTERM and endpoint removal would
// otherwise be reset; the pause trades a little termination latency for that
// window.
func (n *Node) Drain(ctx context.Context) {
	n.mu.Lock()
	n.draining = true
	n.mu.Unlock()
	delay := n.cfg.ShutdownDrain
	if delay <= 0 {
		return
	}
	slog.Info("draining before shutdown", "delay", delay)
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

// Close gracefully shuts down the node.
func (n *Node) Close(ctx context.Context) error {
	n.mu.Lock()
	if !n.closing {
		n.closing = true
		if n.taskListenStop != nil {
			close(n.taskListenStop)
		}
	}
	n.mu.Unlock()
	if n.controlCancel != nil {
		n.controlCancel()
	}
	if err := n.stopMaintenance(ctx); err != nil {
		return err
	}
	if err := n.stopOrphanSweep(ctx); err != nil {
		return err
	}
	n.admissionCtrl.Close()
	n.controlClient.Close()
	// Keep downstream sessions and task dependencies alive until HTTP requests
	// have drained. The caller's deadline also bounds downstream cleanup.
	var shutdownErr error
	if n.server != nil {
		shutdownErr = n.server.Shutdown(ctx)
	}
	generationErr := n.closeGenerations(ctx)
	cleanupErr := n.reg.CloseAllContext(ctx)
	if n.learned != nil {
		_ = n.learned.Close()
	}
	if n.tasks != nil {
		n.tasks.Close()
	}
	n.auditWriter.Close()

	return errors.Join(shutdownErr, cleanupErr, generationErr)
}
