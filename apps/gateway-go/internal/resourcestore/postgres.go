package resourcestore

import (
	"context"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-platform/contracts"
)

// Postgres is the durable cross-replica ownership table.
//
// It is the authoritative shared state for a multi-replica Gateway: every
// replica reads and writes the same rows, so a `resources/read` landing on a
// replica that never saw the originating `tools/call` still resolves. Only that
// one table is touched, so a restricted Gateway role needs no DDL rights — the
// Manager, as the single migration owner, creates it.
type Postgres struct {
	pool            learnedResourceDB
	table           string
	ensureSchema    bool
	clock           func() time.Time
	pruneInterval   time.Duration
	lastPrune       time.Time
	pruneMu         sync.Mutex
	pruneBacklog    bool
	pruneCancel     context.CancelFunc
	pruneDone       chan struct{}
	schemaMu        sync.Mutex
	schemaReady     bool
	schemaError     error
	schemaRetryAt   time.Time
	insertChunkSize int
}

// learnedResourceDB keeps the store testable at the actual SQL boundary.
type learnedResourceDB interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
	Close()
}

// PostgresOptions configures the shared table store.
type PostgresOptions struct {
	ConnectionString string
	Table            string
	EnsureSchema     bool
	Now              func() time.Time
	PruneInterval    time.Duration
}

// NewPostgres opens the shared routing table.
func NewPostgres(ctx context.Context, options PostgresOptions) (*Postgres, error) {
	table := strings.TrimSpace(options.Table)
	if table == "" {
		table = contracts.LearnedResourceDefaultTable
	}
	if _, err := contracts.ParseQualifiedTable("Learned-resource", table, 40); err != nil {
		return nil, err
	}
	poolConfig, err := pgxpool.ParseConfig(options.ConnectionString)
	if err != nil {
		return nil, fmt.Errorf("parse learned-resource connection string: invalid PostgreSQL settings")
	}
	poolConfig.MaxConns = 2
	poolConfig.ConnConfig.RuntimeParams["application_name"] = "mcp-platform-gateway"
	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, fmt.Errorf("create learned-resource pool: %w", err)
	}

	clock := options.Now
	if clock == nil {
		clock = time.Now
	}
	pruneInterval := options.PruneInterval
	if pruneInterval <= 0 {
		pruneInterval = time.Minute
	}

	store := &Postgres{
		pool:            pool,
		table:           table,
		ensureSchema:    options.EnsureSchema,
		clock:           clock,
		pruneInterval:   pruneInterval,
		insertChunkSize: contracts.LearnedResourceMaxPush,
	}
	store.startPruneMaintenance()
	return store, nil
}

// Remember writes one batch, deduplicated by (key, server_id).
//
// PostgreSQL rejects an ON CONFLICT DO UPDATE that would touch the same row twice
// in a single statement, so a batch mentioning one pair twice has to collapse
// first; the longest TTL wins.
func (s *Postgres) rememberLegacy(ctx context.Context, entries []contracts.LearnedResourceEntry) error {
	if len(entries) == 0 {
		return nil
	}
	if err := s.ensureReady(ctx); err != nil {
		return err
	}

	pending := make(map[string]contracts.LearnedResourceEntry, len(entries))
	order := make([]string, 0, len(entries))
	for _, entry := range entries {
		id := entry.Key + "\x00" + entry.ServerID
		previous, seen := pending[id]
		if !seen {
			order = append(order, id)
		}
		if !seen || learnedResourceTTL(previous.TTLMS) < learnedResourceTTL(entry.TTLMS) {
			pending[id] = entry
		}
	}

	now := s.clock()
	// Validate all keys before the first write. Chunking bounds parameters and
	// round trips, while each INSERT atomically upserts one deduplicated batch.
	keys := make(map[string][]byte, len(order))
	for _, id := range order {
		key, err := hex.DecodeString(pending[id].Key)
		if err != nil {
			return fmt.Errorf("learned resource key must be hex: %w", err)
		}
		keys[id] = key
	}
	chunkSize := s.insertChunkSize
	if chunkSize <= 0 {
		chunkSize = contracts.LearnedResourceMaxPush
	}
	for start := 0; start < len(order); start += chunkSize {
		end := min(start+chunkSize, len(order))
		var statement strings.Builder
		fmt.Fprintf(&statement, "INSERT INTO %s (resource_key, server_id, expires_at) SELECT pending.resource_key, pending.server_id, pending.expires_at FROM (VALUES ", s.table)
		args := make([]any, 0, (end-start)*3)
		for index, id := range order[start:end] {
			if index > 0 {
				statement.WriteByte(',')
			}
			base := index*3 + 1
			fmt.Fprintf(&statement, "($%d::bytea,$%d::text,$%d::timestamptz)", base, base+1, base+2)
			entry := pending[id]
			args = append(args, keys[id], entry.ServerID, now.Add(learnedResourceTTL(entry.TTLMS)))
		}
		targetTable, _ := contracts.LearnedResourceTargetTable(s.table)
		statement.WriteString(") AS pending(resource_key, server_id, expires_at) WHERE NOT EXISTS (SELECT 1 FROM " + targetTable + " bound WHERE bound.resource_key = pending.resource_key AND bound.server_id = pending.server_id AND bound.expires_at > now()) ON CONFLICT (resource_key, server_id) DO UPDATE SET expires_at = GREATEST(" + s.table + ".expires_at, EXCLUDED.expires_at), updated_at = now()")
		if _, err := s.pool.Exec(ctx, statement.String(), args...); err != nil {
			return err
		}
	}
	return nil
}

// Owners returns the live server ids that own a key. The table already filters
// by expiry, so the caller's clock is unused.
func (s *Postgres) Owners(ctx context.Context, key string) ([]string, error) {
	owners, err := s.Targets(ctx, key)
	return contracts.LearnedResourceServerIDs(owners), err
}

// Close releases the pool.
func (s *Postgres) Close() error {
	if s.pruneCancel != nil {
		s.pruneCancel()
		<-s.pruneDone
	}
	if s.pool != nil {
		s.pool.Close()
	}
	return nil
}

// ensureReady checks for the table once, retrying after a failure instead of
// poisoning the store for the lifetime of the process.
//
// `to_regclass` is a catalog lookup and needs no DDL privilege, so a Gateway
// running with a restricted role finds the Manager-created table and never
// issues DDL at all.
func (s *Postgres) ensureReady(ctx context.Context) error {
	if !s.ensureSchema {
		return nil
	}
	s.schemaMu.Lock()
	defer s.schemaMu.Unlock()
	if s.schemaReady {
		return nil
	}
	if s.schemaError != nil && s.clock().Before(s.schemaRetryAt) {
		return s.schemaError
	}
	s.schemaError = nil

	var present *string
	targetTable, _ := contracts.LearnedResourceTargetTable(s.table)
	if err := s.pool.QueryRow(ctx, "SELECT CASE WHEN to_regclass($1) IS NOT NULL AND to_regclass($2) IS NOT NULL THEN $1::text END", s.table, targetTable).Scan(&present); err != nil {
		s.schemaError = err
		s.schemaRetryAt = s.clock().Add(time.Second)
		return err
	}
	if present != nil && *present != "" {
		s.schemaReady = true
		return nil
	}

	statements, err := contracts.LearnedResourceStatements(s.table)
	if err != nil {
		s.schemaError = err
		s.schemaRetryAt = s.clock().Add(time.Second)
		return err
	}
	for _, statement := range statements {
		if _, err := s.pool.Exec(ctx, statement); err != nil {
			s.schemaError = err
			s.schemaRetryAt = s.clock().Add(time.Second)
			return err
		}
	}
	slog.Info("learned-resource table created", "table", s.table)
	s.schemaReady = true
	return nil
}

// pruneIfDue removes expired rows. They are already invisible to reads; this
// only stops unbounded growth.
func (s *Postgres) pruneIfDue(ctx context.Context, now time.Time) {
	s.pruneMu.Lock()
	defer s.pruneMu.Unlock()
	interval := s.pruneInterval
	if s.pruneBacklog {
		interval = min(interval, time.Second)
	}
	if now.Sub(s.lastPrune) < interval {
		return
	}
	s.lastPrune = now
	wasBehind := s.pruneBacklog
	statements, err := contracts.LearnedResourceRetentionSQL(s.table)
	if err != nil {
		return
	}
	s.pruneBacklog = false
	for _, statement := range statements {
		behind := false
		for range 8 {
			tag, err := s.pool.Exec(ctx, statement)
			if err != nil {
				slog.Warn("learned-resource prune failed", "error", err)
				return
			}
			behind = tag.RowsAffected() >= 500
			if !behind || ctx.Err() != nil {
				break
			}
		}
		s.pruneBacklog = s.pruneBacklog || behind
	}
	if s.pruneBacklog && !wasBehind {
		slog.Warn("learned-resource retention has a backlog; continuing bounded batches")
	}
}
