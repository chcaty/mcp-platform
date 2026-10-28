package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"sync"

	"github.com/mcp-platform/manager/internal/ownership"
	"github.com/mcp-platform/manager/internal/platform"
	auditstore "github.com/mcp-platform/manager/internal/storage/audit"
	configstore "github.com/mcp-platform/manager/internal/storage/config"
	"github.com/mcp-platform/manager/internal/storage/postgres"
	resourcestore "github.com/mcp-platform/manager/internal/storage/resources"
)

// State bundles the initialised platform state handed to the HTTP server.
type State struct {
	// Config is the resolved bootstrap configuration.
	Config *Config
	// Hosting is the resolved hosting mode and its capabilities.
	Hosting platform.HostingModeInfo
	// Database is the connection pool; nil when no database is configured.
	Database *postgres.DB
	// ConfigStore reads and writes the platform configuration.
	ConfigStore *configstore.Store
	// AuditStore appends and queries audit events.
	AuditStore *auditstore.Store
	// LearnedResources is the Gateway's shared dynamic-resource routing table.
	LearnedResources *resourcestore.Store

	owner     *ownership.Guard
	closeOnce sync.Once
	closeErr  error
}

// StateOptions configures Initialize.
type StateOptions struct {
	Config *Config
	// RequireDatabase fails startup when the database is unreachable.
	RequireDatabase bool
}

// Initialize opens the database (when configured), resolves the hosting mode,
// prepares the schema and returns the assembled state. It degrades gracefully
// when DATABASE_URL is unset.
func Initialize(ctx context.Context, options StateOptions) (*State, error) {
	config := options.Config
	if config == nil {
		return nil, errors.New("bootstrap: a configuration is required")
	}

	hosting, err := platform.ResolveHostingMode(config.HostingMode, config.LocalSourcesEnabled, config.RuntimeControlEnabled)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: resolve hosting mode: %w", err)
	}

	state := &State{Config: config, Hosting: hosting}
	state.owner, err = acquireOwnership(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: acquire state ownership: %w", err)
	}
	startupCtx, cancelStartup := context.WithCancelCause(ctx)
	defer cancelStartup(nil)
	stopOwnershipWatch := context.AfterFunc(state.Context(), func() {
		cancelStartup(context.Cause(state.Context()))
	})
	defer stopOwnershipWatch()
	if err := importLegacyState(startupCtx, config); err != nil {
		return nil, errors.Join(err, state.Close())
	}
	if err := initializeDatabase(startupCtx, state, options); err != nil {
		return nil, errors.Join(err, context.Cause(state.Context()), state.Close())
	}
	if err := context.Cause(startupCtx); err != nil {
		return nil, errors.Join(err, state.Close())
	}
	return state, nil
}

// initializeDatabase opens the pool, prepares the schema and builds the stores.
//
// The schema is created by postgres.Open, so a successful Open means the tables
// the stores need already exist.
func initializeDatabase(ctx context.Context, state *State, options StateOptions) error {
	config := state.Config

	// DATA_BACKEND, not the presence of a connection string, selects the
	// backend — exactly as initializeManagerState does in
	// the removed apps/manager/src/bootstrap/state.ts. A deployment may set DATABASE_URL for
	// the *Gateway's* shared stores while keeping DATA_BACKEND=json (which is the
	// documented default); switching the control plane onto PostgreSQL in that
	// case makes every existing server, repository and deployment disappear from
	// the Console without a single error.
	if config.DataBackend != DataBackendPostgres {
		slog.Info("[db] json state backend (files under MCP_DATA_DIR)", "dataDir", config.DataDir)
		configStore := configstore.NewFile(config.PlatformConfigPath)
		if _, err := configStore.Load(ctx); err != nil {
			slog.Warn("platform configuration could not be loaded; serving defaults", "error", err)
		}
		state.ConfigStore = configStore
		state.AuditStore = auditstore.NewFile(config.AuditLogPath)
		return nil
	}

	if config.DatabaseURL == "" {
		if options.RequireDatabase {
			return errors.New("bootstrap: DATABASE_URL is required but is not set")
		}
		slog.Info("[db] no DATABASE_URL configured; running without persistent storage")
		return nil
	}

	db, err := postgres.Open(ctx, config.DatabaseURL, postgres.OpenOptions{
		AuditRetentionDays: &config.AuditRetentionDays,
		Strict:             config.SchemaStrict,
		WriterContext:      state.Context(),
	})
	if err != nil {
		if options.RequireDatabase {
			return fmt.Errorf("bootstrap: open database: %w", err)
		}
		slog.Warn("database unavailable; continuing without persistent storage", "error", err)
		return nil
	}

	state.Database = db

	if schemaErr := db.SchemaError(); schemaErr != nil {
		// The pool still works, but a schema that is not up to date is the
		// difference between "empty" and "misread", so say so at this level too.
		slog.Error("[db] schema is not up to date; some features will misbehave",
			"error", schemaErr,
			"hint", "set MCP_SCHEMA_STRICT=1 to refuse to start instead")
	}

	configStore := configstore.NewPostgres(db.Pool)
	if _, err := configStore.Load(ctx); err != nil {
		// The store still answers with defaults, so a broken document must not
		// stop the Manager from serving the health endpoints.
		slog.Warn("platform configuration could not be loaded; serving defaults", "error", err)
	}
	state.ConfigStore = configStore
	// The JSONL file stays attached as a fallback sink: losing an audit row is
	// worse than a duplicate file copy, and a single failed insert must not drop
	// the event (mirrors the try/catch in the removed apps/manager/src/audit-log.ts).
	state.AuditStore = auditstore.NewPostgres(db.Pool).WithFallbackPath(config.AuditLogPath)
	state.LearnedResources = resourcestore.New(db.Pool)

	slog.Info("[db] postgres state backend ready", "host", databaseHost(config.DatabaseURL),
		"auditRetentionDays", config.AuditRetentionDays)
	return nil
}

// Close releases the database before allowing another Manager to own the state.
func (s *State) Close() error {
	if s == nil {
		return nil
	}
	s.closeOnce.Do(func() {
		if s.Database != nil {
			s.Database.Close()
			s.Database = nil
		}
		if s.owner != nil {
			s.closeErr = s.owner.Close()
		}
	})
	return s.closeErr
}

// databaseHost extracts the host of a connection string for a log line. It never
// returns credentials: only the host and port are reported.
func databaseHost(connectionString string) string {
	parsed, err := url.Parse(connectionString)
	if err != nil || parsed.Host == "" {
		return "configured"
	}
	return parsed.Host
}
