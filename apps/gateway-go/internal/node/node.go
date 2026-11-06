// Package node assembles and runs the Gateway data plane.
package node

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
	"github.com/mcp-platform/gateway/internal/download"
	"github.com/mcp-platform/gateway/internal/gateway"
	"github.com/mcp-platform/gateway/internal/metrics"
	"github.com/mcp-platform/gateway/internal/ratelimit"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/gateway/internal/resourcestore"
	"github.com/mcp-platform/gateway/internal/routetarget"
	"github.com/mcp-platform/gateway/internal/taskstore"
	"github.com/mcp-platform/gateway/internal/tasktoken"
	"golang.org/x/sync/semaphore"
)

// Node is the top-level Gateway data-plane process.
type Node struct {
	policyIdentity    control.PolicyIdentity
	owner             *Node
	published         *routingGeneration
	generations       map[*routingGeneration]struct{}
	retirementContext context.Context
	retirementCancel  context.CancelFunc
	closing           bool // guarded by mu; cancellation may precede closeGate
	closeGate         chan struct{}
	closed            bool // guarded by closeGate
	closeErr          error
	dependencies      dependencyCleanup
	startAttempted    bool // guarded by closeGate
	requestCancel     context.CancelFunc
	cfg               *config.Config
	controlClient     *control.Client
	reg               *registry.Registry
	authenticator     *identity.Authenticator
	jwks              *identity.JWKSClient
	gatewayHandler    *gateway.Handler
	toolMetrics       *metrics.ToolCallMetrics
	auditWriter       *audit.Writer
	limiter           *ratelimit.Limiter
	admissionCtrl     *admission.Controller
	// serverLoads caches each server's task backlog for admission. A background
	// worker refreshes it independently of snapshots, never per request.
	serverLoads   map[string]int
	downloadProxy *download.Proxy
	tasks         taskstore.Store
	taskTokens    *tasktoken.Codec
	learned       resourcestore.Store

	snapshotGate         *semaphore.Weighted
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
	taskOrphans          map[string]time.Time                  // guarded by snapshotGate; when this absence began
	pendingPodSweeps     map[routetarget.Replica]podSweepRetry // guarded by snapshotGate
	taskCleanupBacklog   bool
	taskCleanupError     string
	taskCleanupUpdatedAt time.Time
	controlCancel        context.CancelFunc // guarded by mu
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
	return NewWithContext(context.Background(), cfg)
}

// NewWithContext makes database initialization cancelable. Optional audit
// failures retain the file fallback; required shared task storage still fails.
func NewWithContext(ctx context.Context, cfg *config.Config) (*Node, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cfg == nil {
		return nil, errors.New("Gateway configuration is required")
	}
	auditWriter, err := newAuditWriter(ctx, cfg)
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
		closeGate:    make(chan struct{}, 1),
		snapshotGate: semaphore.NewWeighted(1),
		cfg:          cfg,
		reg: registry.New(
			registry.WithConnectTimeout(cfg.ConnectTimeout),
			registry.WithRequestTimeout(cfg.RequestTimeout),
		),
		auditWriter:    auditWriter,
		toolMetrics:    metrics.NewToolCallMetrics(),
		limiter:        limiter,
		admissionCtrl:  admission.New(admissionCfg),
		downloadProxy:  download.New(cfg.DownloadKeys()),
		taskTokens:     tasktoken.New(cfg.TaskKeys()),
		taskOrphans:    make(map[string]time.Time),
		serverLoads:    make(map[string]int),
		taskChanges:    make(chan struct{}, 1),
		taskListenStop: make(chan struct{}),
	}
	initialized := false
	defer func() {
		if !initialized {
			cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = n.Close(cleanup)
		}
	}()

	// Initialize task store.
	if cfg.TaskStoreEnabled && cfg.DatabaseURL != "" {
		initCtx, cancel := context.WithTimeout(ctx, databaseConnectTimeout(cfg))
		ts, err := taskstore.NewPostgres(initCtx, cfg.DatabaseURL, cfg.TaskTable, cfg.TaskEnsureSchema)
		cancel()
		if err != nil {
			return nil, fmt.Errorf("init task store: %w", err)
		}
		n.tasks = ts
		slog.Info("task state shared through PostgreSQL", "ttl", cfg.TaskTTL)
	} else if cfg.TaskStoreEnabled {
		n.tasks = taskstore.NewMemory()
		slog.Warn("task store is in-memory: legacy task tokens need the original Gateway's record and task counts are not shared across Gateways")
	}

	// Dynamic resource ownership. A shared database is authoritative for a
	// multi-replica Gateway; without one the mapping is mirrored through the
	// Manager, which needs no extra infrastructure. Either way the node-local
	// cache is always present, so routing keeps working during an outage.
	n.learned = newLearnedResourceStore(ctx, cfg)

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
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	initialized = true

	return n, nil
}
