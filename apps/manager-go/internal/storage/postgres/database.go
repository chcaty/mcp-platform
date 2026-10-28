// Package postgres owns PostgreSQL pools, schema initialization, migrations and diagnostics.
// Package database manages the PostgreSQL connection pool and schema.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-platform/contracts"
)

// DB wraps a pgx connection pool with schema management.
type DB struct {
	Pool *pgxpool.Pool

	// schemaErr records the last schema-initialization failure. The pool still
	// serves requests — a running Manager must not be taken down by a DDL
	// problem — but the failure is reported instead of swallowed, and
	// OpenOptions.Strict turns it into a startup error.
	schemaErr error
}

// OpenOptions configures the pool and optional schema initialization.
type OpenOptions struct {
	// AuditRetentionDays bounds PostgreSQL audit history; nil uses the contract
	// default, and an explicit 0 keeps every partition.
	AuditRetentionDays *int
	// Strict makes a schema failure a startup error, for a deployment that
	// would rather not serve with a broken schema.
	Strict bool
	// WriterContext is the independent ownership lifetime for Manager startup.
	// Nil preserves unguarded access for standalone database diagnostics.
	WriterContext context.Context
	// ReadOnly skips migrations and seeds, and asks PostgreSQL to reject writes
	// by default on every connection. Schema diagnostics use this mode.
	ReadOnly bool
}

// Open creates a database pool and initializes its schema unless ReadOnly is set.
func Open(ctx context.Context, connString string, options OpenOptions) (*DB, error) {
	cfg, err := pgxpool.ParseConfig(connString)
	if err != nil {
		return nil, errors.New("invalid PostgreSQL connection configuration")
	}
	return openPool(ctx, cfg, options)
}

func openPool(ctx context.Context, cfg *pgxpool.Config, options OpenOptions) (*DB, error) {
	cfg.MaxConns = 10
	cfg.ConnConfig.RuntimeParams["application_name"] = "mcp-platform-manager"
	if options.ReadOnly {
		cfg.ConnConfig.RuntimeParams["application_name"] = "mcp-platform-db-check"
		cfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	}
	restrictWriter(cfg, options.WriterContext)

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}

	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}

	db := &DB{Pool: pool}
	if options.ReadOnly {
		return db, nil
	}
	migrationErr := runMigrations(ctx, pool)
	db.schemaErr = errors.Join(migrationErr, db.ensureSchema(ctx, options))
	if db.schemaErr != nil {
		slog.Error("database schema is not up to date; requests may fail",
			"error", db.schemaErr, "strict", options.Strict)
		if options.Strict {
			pool.Close()
			return nil, fmt.Errorf("initialize schema: %w", db.schemaErr)
		}
	}

	return db, nil
}

// SchemaError reports the last schema initialization failure, if any.
func (db *DB) SchemaError() error { return db.schemaErr }

// Close closes the connection pool.
func (db *DB) Close() {
	db.Pool.Close()
}

func (db *DB) ensureSchema(ctx context.Context, options OpenOptions) error {
	if err := db.warnAboutLegacySchema(ctx); err != nil {
		slog.Warn("legacy schema inspection failed", "error", err)
	}

	// The audit parent is partitioned, so the maintenance planner has to know
	// which partitions already exist before it can attach the forward window.
	// A missing parent is normal on a first start.
	existing, err := db.AuditPartitions(ctx)
	if err != nil {
		slog.Debug("audit partition listing skipped", "error", err)
		existing = nil
	}

	statements, err := PlatformStatements(PlatformSchemaOptions{
		Now:                     time.Now().UTC(),
		ExistingAuditPartitions: existing,
		AuditRetentionDays:      options.AuditRetentionDays,
	})
	if err != nil {
		return err
	}

	var failures []error
	for _, statement := range statements {
		if _, err := db.Pool.Exec(ctx, statement); err != nil {
			// Keep going: one failed statement (a permission problem on a single
			// table, say) must not skip the rest of the schema, but it does have
			// to be reported rather than swallowed.
			slog.Error("schema statement failed", "error", err, "statement", summarize(statement))
			failures = append(failures, fmt.Errorf("%s: %w", summarize(statement), err))
		}
	}

	// The single-row documents need their row to exist.
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO mcp_platform.platform_config (id, payload) VALUES (1, '{}')
ON CONFLICT (id) DO NOTHING`); err != nil {
		slog.Error("platform_config seed failed", "error", err)
		failures = append(failures, err)
	}

	if len(failures) > 0 {
		return fmt.Errorf("%d schema statement(s) failed: %w", len(failures), errors.Join(failures...))
	}
	slog.Info("database schema ready", "statements", len(statements))
	return nil
}

// AuditPartitions lists the audit parent's existing partition relation names.
func (db *DB) AuditPartitions(ctx context.Context) ([]string, error) {
	query, err := contracts.AuditPartitionListSQL(contracts.AuditEventDefaultTable)
	if err != nil {
		return nil, err
	}
	rows, err := db.Pool.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var partitions []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		partitions = append(partitions, name)
	}
	return partitions, rows.Err()
}

// legacyArtifact is a leftover object from the pre-normalization Go schema.
//
// These are reported, never migrated or dropped: the Go implementation was
// never deployed, so anything found here is a developer's leftover, and
// silently rewriting it would be worse than saying so out loud.
type legacyArtifact struct {
	Table  string
	Column string // empty for a whole table
}

var legacyArtifacts = []legacyArtifact{
	{Table: "mcp_platform.repositories"},
	{Table: "mcp_platform.documents"},
	{Table: "mcp_platform.ssh_keys"},
	{Table: "mcp_platform.mcp_learned_resource"},
	{Table: "mcp_platform.platform_accounts"},
	{Table: "mcp_platform.platform_config", Column: "config"},
}

// warnAboutLegacySchema reports leftover objects from the earlier Go schema,
// plus audit partitions that use another naming scheme (the monthly partitions
// this implementation used to create would make the daily window overlap).
func (db *DB) warnAboutLegacySchema(ctx context.Context) error {
	found, err := db.LegacyObjects(ctx)
	if err != nil {
		return err
	}
	if len(found) > 0 {
		slog.Warn("legacy schema objects detected; they are ignored, not migrated",
			"objects", found,
			"hint", "drop them once you have confirmed they hold no data you need")
	}
	return nil
}

// LegacyObjects lists the objects the platform no longer uses: tables and
// columns from the pre-normalization Go schema, and audit partitions that do
// not follow the daily naming convention.
func (db *DB) LegacyObjects(ctx context.Context) ([]string, error) {
	var found []string
	for _, artifact := range legacyArtifacts {
		present := false
		var err error
		if artifact.Column == "" {
			present, err = db.tableExists(ctx, artifact.Table)
		} else {
			present, err = db.columnExists(ctx, artifact.Table, artifact.Column)
		}
		if err != nil {
			return nil, err
		}
		if present {
			name := artifact.Table
			if artifact.Column != "" {
				name += "." + artifact.Column
			}
			found = append(found, name)
		}
	}

	if partitions, err := db.AuditPartitions(ctx); err == nil {
		for _, partition := range partitions {
			if _, ok := contracts.ParseAuditPartitionDay(contracts.AuditEventDefaultTable, partition); !ok {
				found = append(found, "audit partition "+partition+" (not a daily partition of this platform)")
			}
		}
	}
	return found, nil
}

func (db *DB) tableExists(ctx context.Context, table string) (bool, error) {
	var present *string
	if err := db.Pool.QueryRow(ctx, "SELECT to_regclass($1)::text", table).Scan(&present); err != nil {
		return false, err
	}
	return present != nil && *present != "", nil
}

// columnExists reports whether a column exists, using information_schema so a
// missing table reads as "absent" rather than raising an error.
func (db *DB) columnExists(ctx context.Context, table, column string) (bool, error) {
	schema, name := "public", table
	if index := strings.Index(table, "."); index >= 0 {
		schema, name = table[:index], table[index+1:]
	}
	var found *string
	err := db.Pool.QueryRow(ctx, `SELECT column_name FROM information_schema.columns
WHERE table_schema = $1 AND table_name = $2 AND column_name = $3`, schema, name, column).Scan(&found)
	if err != nil {
		// pgx returns ErrNoRows when the column is absent.
		return false, nil
	}
	return found != nil, nil
}

// summarize returns the first line of a statement, for logs and error messages.
func summarize(statement string) string {
	line := statement
	if index := strings.IndexByte(statement, '\n'); index >= 0 {
		line = statement[:index]
	}
	if len(line) > 120 {
		line = line[:120]
	}
	return line
}
