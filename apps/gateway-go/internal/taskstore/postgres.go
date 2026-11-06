package taskstore

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/routetarget"
)

const taskRecordDefaultTable = "mcp_platform.task_record"

// Postgres is a durable, cross-replica task store backed by PostgreSQL.
type Postgres struct {
	pool  *pgxpool.Pool
	table string
}

// NewPostgres creates a PG-backed task store.
func NewPostgres(ctx context.Context, connString, table string, ensureSchema bool) (*Postgres, error) {
	if table == "" {
		table = taskRecordDefaultTable
	}
	if _, err := contracts.TaskRecordStatements(table); err != nil {
		return nil, fmt.Errorf("invalid task store table: %w", err)
	}

	cfg, err := pgxpool.ParseConfig(connString)
	if err != nil {
		return nil, fmt.Errorf("parse connection string: invalid PostgreSQL settings")
	}
	cfg.MaxConns = 2
	cfg.ConnConfig.RuntimeParams["application_name"] = "mcp-platform-gateway"

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}

	s := &Postgres{pool: pool, table: table}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to task store: %w", err)
	}

	if ensureSchema {
		if err := s.ensureTable(ctx); err != nil {
			pool.Close()
			return nil, fmt.Errorf("ensure task store schema: %w", err)
		}
	}
	// The Manager normally owns migrations. Check the relation and read grant
	// now rather than advertising Tasks and failing the first request.
	rows, err := pool.Query(ctx, fmt.Sprintf("SELECT task_id FROM %s LIMIT 0", table))
	if err != nil {
		pool.Close()
		return nil, fmt.Errorf("check task store table: %w", err)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		pool.Close()
		return nil, fmt.Errorf("check task store table: %w", err)
	}

	return s, nil
}

func (s *Postgres) ensureTable(ctx context.Context) error {
	var present *string
	err := s.pool.QueryRow(ctx, "SELECT to_regclass($1)::text", s.table).Scan(&present)
	if err != nil {
		return err
	}
	if present != nil && *present != "" {
		return nil
	}
	// The Manager owns migrations; a Gateway replica falls back to the shared
	// statements only when the table is genuinely missing, which is what lets it
	// run under a role with no DDL privilege. The statements come from the
	// contract so this can never drift from the Manager's copy — including the
	// column defaults and the three indexes.
	stmts, err := contracts.TaskRecordStatements(s.table)
	if err != nil {
		return err
	}
	for _, stmt := range stmts {
		if _, err := s.pool.Exec(ctx, stmt); err != nil {
			return err
		}
	}
	slog.Info("task-record table created", "table", s.table)
	return nil
}

func (s *Postgres) Set(ctx context.Context, record *contracts.TaskRecord) error {
	ownerHash, err := hex.DecodeString(record.OwnerHash)
	if err != nil || len(ownerHash) != 32 {
		return fmt.Errorf("invalid owner hash")
	}
	resultJSON, err := encodeTaskResult(record.Result)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (task_id, source_server_id, pod_id, owner_hash, status, result, error, created_at, updated_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8::timestamptz, $9::timestamptz, $10::timestamptz)
		ON CONFLICT (task_id, source_server_id) DO UPDATE SET
			pod_id     = EXCLUDED.pod_id,
			updated_at = EXCLUDED.updated_at,
			expires_at = GREATEST(%s.expires_at, EXCLUDED.expires_at),
			status     = EXCLUDED.status,
			result     = EXCLUDED.result,
			error      = EXCLUDED.error
		WHERE %s.status IN ('working', 'input_required')`, s.table, s.table, s.table),
		record.TaskID, record.SourceServerID, nullStr(record.PodID),
		ownerHash, record.Status, resultJSON, nullStr(record.Error),
		record.CreatedAt, record.UpdatedAt, record.ExpiresAt,
	)
	return err
}

func (s *Postgres) Get(ctx context.Context, taskID, sourceServerID string) (*contracts.TaskRecord, error) {
	row := s.pool.QueryRow(ctx, fmt.Sprintf(`
		SELECT task_id, source_server_id, pod_id, encode(owner_hash, 'hex'),
		       status, result, error, created_at, updated_at, expires_at
		FROM %s WHERE task_id = $1 AND source_server_id = $2 AND expires_at > now()`, s.table),
		taskID, sourceServerID)
	record, err := scanTaskRecord(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return record, err
}

func (s *Postgres) UpdateStatus(ctx context.Context, taskID, sourceServerID string, update Update) error {
	resultJSON, err := encodeTaskResult(update.Result)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, fmt.Sprintf(`
		UPDATE %s SET status=$3, pod_id=COALESCE($4, pod_id),
			result=CASE WHEN $5::jsonb IS NULL THEN result ELSE $5::jsonb END,
			error=$6, updated_at=now(), expires_at=COALESCE($7::timestamptz, expires_at)
		WHERE task_id=$1 AND source_server_id=$2
		AND (status IN ('working', 'input_required') OR status=$3 OR (status='canceled' AND $3='cancelled'))`, s.table),
		taskID, sourceServerID, update.Status, nullStr(update.PodID),
		resultJSON, nullStr(update.Error), nullStr(update.ExpiresAt))
	return err
}

func (s *Postgres) CountActiveByServer(ctx context.Context) (map[string]int, error) {
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT source_server_id, COUNT(*) FROM %s
		WHERE status IN ('working', 'input_required') AND expires_at > now() GROUP BY source_server_id`, s.table))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := make(map[string]int)
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		counts[id] = n
	}
	return counts, rows.Err()
}

func (s *Postgres) CountActiveByPod(ctx context.Context) (map[routetarget.Replica]int, error) {
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT source_server_id, pod_id, COUNT(*) FROM %s
		WHERE status IN ('working', 'input_required') AND pod_id IS NOT NULL AND expires_at > now() GROUP BY source_server_id, pod_id`, s.table))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := make(map[routetarget.Replica]int)
	for rows.Next() {
		var replica routetarget.Replica
		var n int
		if err := rows.Scan(&replica.ServerID, &replica.PodID, &n); err != nil {
			return nil, err
		}
		counts[replica] = n
	}
	return counts, rows.Err()
}

func (s *Postgres) FailTasksOnPods(ctx context.Context, sourceServerID string, podIDs []string, departedAt time.Time, errMsg string) (int, error) {
	if len(podIDs) == 0 {
		return 0, nil
	}
	tag, err := s.pool.Exec(ctx, fmt.Sprintf(`
		UPDATE %s SET status='failed', error=$3, updated_at=now()
		WHERE status IN ('working', 'input_required') AND source_server_id=$1 AND pod_id = ANY($2::text[]) AND updated_at <= $4`, s.table), sourceServerID, podIDs, errMsg, departedAt)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (s *Postgres) FailTasksForServer(ctx context.Context, sourceServerID, errMsg string) (int, error) {
	tag, err := s.pool.Exec(ctx, fmt.Sprintf(`
		UPDATE %s SET status='failed', error=$2, updated_at=now()
		WHERE status IN ('working', 'input_required') AND source_server_id=$1`, s.table), sourceServerID, errMsg)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (s *Postgres) Cleanup(ctx context.Context) (int, error) {
	tag, err := s.pool.Exec(ctx, fmt.Sprintf(`DELETE FROM %s WHERE ctid IN (SELECT ctid FROM %s WHERE expires_at < now() ORDER BY expires_at LIMIT 500 FOR UPDATE SKIP LOCKED)`, s.table, s.table))
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (s *Postgres) Close() error {
	s.pool.Close()
	return nil
}

// Shared reports true: every replica reads and writes the same table, which is
// what makes a task poll routable from whichever replica receives it.
func (s *Postgres) Shared() bool { return true }

// --- helpers ---

type scannable interface {
	Scan(dest ...any) error
}

func scanTaskRecord(row scannable) (*contracts.TaskRecord, error) {
	var r contracts.TaskRecord
	var ownerHash string
	var createdAt, updatedAt, expiresAt time.Time
	var resultJSON []byte
	var podID, errMsg *string
	err := row.Scan(&r.TaskID, &r.SourceServerID, &podID, &ownerHash,
		&r.Status, &resultJSON, &errMsg, &createdAt, &updatedAt, &expiresAt)
	if err != nil {
		return nil, err
	}
	r.OwnerHash = ownerHash
	r.CreatedAt = createdAt.UTC().Format(time.RFC3339Nano)
	r.UpdatedAt = updatedAt.UTC().Format(time.RFC3339Nano)
	r.ExpiresAt = expiresAt.UTC().Format(time.RFC3339Nano)
	if podID != nil {
		r.PodID = *podID
	}
	if errMsg != nil {
		r.Error = *errMsg
	}
	if resultJSON != nil {
		r.Result, err = decodeTaskResult(resultJSON)
		if err != nil {
			return nil, err
		}
	}
	return &r, nil
}

func nullStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
