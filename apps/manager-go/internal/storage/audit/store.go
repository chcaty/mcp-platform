// Package audit stores management audit events with PostgreSQL and JSONL fallback.
package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-platform/contracts"
)

// Store persists and queries platform audit events.
//
// The row layout is owned by the removed packages/contracts (`auditEventStatements`): a
// partitioned parent with the flattened columns the Console filters on plus a
// JSONB `payload` that preserves the whole event verbatim. The Manager and the
// Gateway write into the same table, each stamping its own `source`, so the
// Console's `/api/audit` shows one trail.
type Store struct {
	pool *pgxpool.Pool
	path string

	warnMu sync.Mutex
	warned bool
	fileMu sync.Mutex
}

// NewPostgres creates an audit store.
func NewPostgres(pool *pgxpool.Pool) *Store { return &Store{pool: pool, path: ""} }

// NewFile creates the store used when no database is configured: a
// JSONL file, exactly as the TypeScript AuditLog does with no `database`.
func NewFile(path string) *Store { return &Store{path: path} }

// WithFallbackPath adds the JSONL fallback file to a PostgreSQL store.
//
// Losing an audit row is worse than a duplicate file copy, so a failed insert
// still lands somewhere durable (mirrors the try/catch in audit-log.ts). An
// empty path keeps PostgreSQL as the only sink.
func (s *Store) WithFallbackPath(path string) *Store {
	s.path = path
	return s
}

// Write appends one audit event.
func (s *Store) Write(ctx context.Context, event *contracts.AuditEvent) error {
	if s.pool == nil {
		s.stamp(event)
		return s.appendToFile(event)
	}
	return s.writePostgres(ctx, event)
}

// writePostgres appends one event to the partitioned table, falling back to the
// JSONL file when the insert fails.
func (s *Store) writePostgres(ctx context.Context, event *contracts.AuditEvent) error {
	s.stamp(event)
	// The statement and the row layout both come from the shared contract, so
	// the columns written here are the ones the TypeScript implementation writes
	// (and the ones the schema_contract_test fixture pins).
	statement, err := contracts.AuditEventInsertSQL(contracts.AuditEventDefaultTable)
	if err != nil {
		return err
	}
	args, err := contracts.AuditEventRow(event, contracts.AuditSourceManager)
	if err != nil {
		return err
	}
	if _, err = s.pool.Exec(ctx, statement, args...); err != nil {
		if s.path == "" {
			return err
		}
		s.warnOnce("insert failed, falling back to the JSONL file", err)
		return s.appendToFile(event)
	}
	return nil
}

// stamp fills the fields every backend requires.
func (s *Store) stamp(event *contracts.AuditEvent) {
	if event.Timestamp == "" {
		event.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	// `source` is NOT NULL, and the TypeScript implementation stamps it when the
	// caller left it unset; do the same so neither side has to know the other.
	if event.Source == "" {
		event.Source = contracts.AuditSourceManager
	}
}

// appendToFile appends one event as a JSON line.
func (s *Store) appendToFile(event *contracts.AuditEvent) error {
	if s.path == "" {
		return errors.New("audit: no file path configured")
	}
	s.fileMu.Lock()
	defer s.fileMu.Unlock()

	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	line, err := json.Marshal(event)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(s.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.Write(append(line, '\n'))
	return err
}

// warnOnce logs the first backend failure only; a broken database must not spam
// the log on every request.
func (s *Store) warnOnce(message string, err error) {
	s.warnMu.Lock()
	defer s.warnMu.Unlock()
	if s.warned {
		return
	}
	s.warned = true
	slog.Warn("[audit] "+message, "error", err)
}

// Recent returns the most recent audit events, newest first.
//
// It reads the JSONB payload, exactly like the TypeScript implementation's
// `auditRecentSql`, so both sides see the same rows regardless of who wrote
// them. `id` breaks ties between events sharing a timestamp.
func (s *Store) Recent(ctx context.Context, limit int) ([]contracts.AuditEvent, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	if s.pool == nil {
		return s.readFile(limit)
	}
	recentSQL, err := contracts.AuditRecentSQL(contracts.AuditEventDefaultTable)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, recentSQL, limit)
	if err != nil {
		if s.path == "" {
			return nil, err
		}
		s.warnOnce("query failed, falling back to the JSONL file", err)
		return s.readFile(limit)
	}
	defer rows.Close()

	events := make([]contracts.AuditEvent, 0, limit)
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var event contracts.AuditEvent
		if err := json.Unmarshal(raw, &event); err != nil {
			// A row written by an older schema (or by hand) must not take the
			// whole listing down.
			continue
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if s.path == "" {
		return events, nil
	}
	// A successful database query does not imply that events written to the
	// fallback file during an earlier outage have been imported into Postgres.
	fallback, err := s.readFile(limit)
	if err != nil {
		slog.Warn("[audit] fallback file read failed after database query", "error", err)
		return events, nil
	}
	return mergeRecentAuditEvents(events, fallback, limit), nil
}

func mergeRecentAuditEvents(databaseEvents, fallbackEvents []contracts.AuditEvent, limit int) []contracts.AuditEvent {
	events := append(databaseEvents, fallbackEvents...)
	sort.SliceStable(events, func(i, j int) bool {
		left, leftErr := time.Parse(time.RFC3339Nano, events[i].Timestamp)
		right, rightErr := time.Parse(time.RFC3339Nano, events[j].Timestamp)
		if leftErr == nil && rightErr == nil {
			return left.After(right)
		}
		return events[i].Timestamp > events[j].Timestamp
	})
	if len(events) > limit {
		events = events[:limit]
	}
	return events
}

// readFile returns the most recent events from the JSONL file, newest first.
//
// It reads from the tail so memory and I/O depend on the requested count, not
// the full lifetime of the append-only file. A missing file is empty history.
func (s *Store) readFile(limit int) ([]contracts.AuditEvent, error) {
	s.fileMu.Lock()
	defer s.fileMu.Unlock()

	file, err := os.Open(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return []contracts.AuditEvent{}, nil
		}
		return nil, err
	}
	defer file.Close()

	lines, err := readLastAuditLines(file, limit)
	if err != nil {
		return nil, err
	}
	events := make([]contracts.AuditEvent, 0, len(lines))
	for _, line := range lines {
		var event contracts.AuditEvent
		if err := json.Unmarshal(line, &event); err != nil {
			// One unparsable line must not take the whole listing down.
			continue
		}
		events = append(events, event)
	}
	return events, nil
}

func readLastAuditLines(file *os.File, limit int) ([][]byte, error) {
	offset, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	lines := make([][]byte, 0, limit)
	buf := make([]byte, 64<<10)
	var reversed []byte
	appendLine := func() {
		for i, j := 0, len(reversed)-1; i < j; i, j = i+1, j-1 {
			reversed[i], reversed[j] = reversed[j], reversed[i]
		}
		if line := bytes.TrimSpace(reversed); len(line) > 0 {
			lines = append(lines, line)
		}
		reversed = nil
	}
	for offset > 0 && len(lines) < limit {
		n := len(buf)
		if int64(n) > offset {
			n = int(offset)
		}
		offset -= int64(n)
		if _, err := file.ReadAt(buf[:n], offset); err != nil {
			return nil, err
		}
		for i := n - 1; i >= 0; i-- {
			if buf[i] == '\n' {
				appendLine()
				if len(lines) >= limit {
					break
				}
			} else {
				reversed = append(reversed, buf[i])
			}
		}
	}
	if offset == 0 && len(reversed) > 0 && len(lines) < limit {
		appendLine()
	}
	return lines, nil
}
