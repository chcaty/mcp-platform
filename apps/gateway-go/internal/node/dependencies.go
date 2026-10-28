package node

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-platform/gateway/internal/audit"
	"github.com/mcp-platform/gateway/internal/config"
	"github.com/mcp-platform/gateway/internal/gateway"
	"github.com/mcp-platform/gateway/internal/store"
)

// newAuditWriter builds the audit sinks.
//
// With a database configured the events go to the shared partitioned table the
// Manager reads, with the JSONL file as the fallback sink; without one the file
// is the only sink. The Gateway needs no DDL privilege: the Manager owns the
// table and its daily partitions.
func newAuditWriter(ctx context.Context, cfg *config.Config) (*audit.Writer, error) {
	options := audit.Options{
		Path:    cfg.AuditPath,
		Table:   cfg.AuditTable,
		Timeout: cfg.AuditTimeout,
	}
	if cfg.DatabaseURL != "" && cfg.AuditStoreEnabled {
		poolConfig, err := pgxpool.ParseConfig(cfg.DatabaseURL)
		if err != nil {
			return nil, fmt.Errorf("invalid audit database configuration")
		}
		poolConfig.MaxConns = 2
		poolConfig.ConnConfig.RuntimeParams["application_name"] = "mcp-platform-gateway-audit"
		connectCtx, cancel := context.WithTimeout(ctx, databaseConnectTimeout(cfg))
		defer cancel()
		pool, err := pgxpool.NewWithConfig(connectCtx, poolConfig)
		if err != nil {
			return nil, fmt.Errorf("create audit pool: %w", err)
		}
		if err := pool.Ping(connectCtx); err != nil {
			// An unreachable audit database must not stop the data plane; the
			// JSONL file keeps the trail.
			slog.Warn("audit database is unreachable; writing the JSONL file only", "error", err)
			pool.Close()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		} else {
			options.Pool = pool
		}
	}
	writer, err := audit.New(options)
	if err != nil && options.Pool != nil {
		options.Pool.Close()
	}
	return writer, err
}

// newLearnedResourceStore builds the layered ownership store.
//
// The shared layer is PostgreSQL when a data-plane database is configured (the
// authoritative choice: every replica reads the same rows), otherwise the
// Manager's mirror endpoint. A failure to open the shared layer degrades to the
// node-local cache rather than disabling dynamic URI routing.
func newLearnedResourceStore(ctx context.Context, cfg *config.Config) store.LearnedResourceStore {
	local := store.NewMemoryLearnedResourceStore()
	if !cfg.LearnedEnabled {
		return local
	}
	if cfg.DatabaseURL != "" {
		shared, err := store.NewPostgresLearnedResourceStore(ctx, store.PostgresLearnedResourceStoreOptions{
			ConnectionString: cfg.DatabaseURL,
			Table:            cfg.LearnedTable,
			EnsureSchema:     cfg.LearnedEnsureSchema,
		})
		if err != nil {
			slog.Warn("learned-resource shared store unavailable; using the node-local cache", "error", err)
			return local
		}
		slog.Info("dynamic resource ownership is shared through PostgreSQL", "table", cfg.LearnedTable)
		return store.NewLayeredLearnedResourceStore(local, shared)
	}
	if cfg.ControlAddress != "" {
		shared := store.NewRemoteLearnedResourceStore(cfg.ControlAddress, cfg.ManagerToken, cfg.LearnedTimeout)
		return store.NewLayeredLearnedResourceStore(local, shared)
	}
	return local
}

func databaseConnectTimeout(cfg *config.Config) time.Duration {
	if cfg.ConnectTimeout > 0 {
		return cfg.ConnectTimeout
	}
	return 5 * time.Second
}

// buildGatewayHandler composes the MCP proxy over the current stores.
//
// It is a method rather than an inline call so the test harness builds exactly
// the handler Start builds: a handler assembled separately in a test can silently
// lack the options production passes, which is how the tasks write path stayed
// invisible to the suite.
func (n *Node) buildGatewayHandler() *gateway.Handler {
	var observeToolCall func(string, string, string, time.Duration)
	if n.cfg.MetricsEnabled {
		observeToolCall = n.root().toolMetrics.Observe
	}
	return gateway.New(n.reg, n.auditWriter, n.getGrants, gateway.WithTasks(gateway.TaskOptions{
		Tokens:               n.taskTokens,
		OnChange:             n.signalTaskChange,
		Store:                n.tasks,
		TTL:                  n.cfg.TaskTTL,
		SelectPod:            n.selectPod,
		ReleasePod:           n.releasePod,
		AcquireListen:        n.acquireTaskListen,
		OnListenRead:         n.recordTaskListenRead,
		ListenStop:           n.root().taskListenStop,
		PolicyStop:           n.taskListenPolicyStop,
		SpreadStatelessCalls: n.cfg.SpreadStatelessCalls,
	}),
		gateway.WithAdmission(n),
		gateway.WithLearnedResources(n.learned),
		gateway.WithDownloadProxy(n.downloadProxy),
		gateway.WithPublicBaseURL(n.cfg.PublicBaseURL),
		gateway.WithToolCallObserver(observeToolCall),
		gateway.WithTaskHandler(n.handleTaskRequest),
	)
}
