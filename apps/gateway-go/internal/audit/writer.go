// Package audit provides structured audit logging for the Gateway data plane.
//
// Two sinks, exactly as the removed apps/gateway/src/audit-log.ts:
//
//   - PostgreSQL (`mcp_platform.audit_event`), the shared partitioned table the
//     Manager owns and prunes. It is what makes a data-plane decision visible in
//     the Console's audit page at all: the Manager reads that table, so a
//     JSONL-only Gateway showed an empty audit trail.
//   - A JSONL file, used when no database is configured and as the fallback for
//     a failed insert: losing an audit row is worse than a duplicate file copy.
package audit

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-platform/contracts"
)

// Options configures the audit writer.
type Options struct {
	// Path is the JSONL file. Empty disables the file sink.
	Path string
	// Pool enables the PostgreSQL sink. When non-nil every event is written
	// there, and a failed insert falls back to Path. A successful New transfers
	// ownership to the Writer; the caller retains it when New returns an error.
	Pool *pgxpool.Pool
	// Table is the schema-qualified audit table; defaults to the shared default.
	Table string
	// Source is stamped on events that do not carry one. The Gateway stamps
	// "gateway" so its rows stay distinguishable from the Manager's.
	Source string
	// Timeout bounds one insert. Zero uses 5s: the request path must not wait on
	// a slow database.
	Timeout time.Duration
}

// Writer writes audit events to the configured sinks.
type Writer struct {
	pool      *pgxpool.Pool
	statement string
	timeout   time.Duration
	// source is stamped on events that do not carry one.
	source string

	mu        sync.Mutex
	writers   []io.WriteCloser
	lifecycle sync.RWMutex
	closed    bool
	closeErr  error

	warnMu sync.Mutex
	warned bool
}

// New creates an audit writer.
func New(options Options) (*Writer, error) {
	writer := &Writer{timeout: options.Timeout, source: options.Source}
	if writer.timeout <= 0 {
		writer.timeout = 5 * time.Second
	}
	if writer.source == "" {
		writer.source = contracts.AuditSourceGateway
	}

	if options.Pool != nil {
		table := options.Table
		if table == "" {
			table = contracts.AuditEventDefaultTable
		}
		statement, err := contracts.AuditEventInsertSQL(table)
		if err != nil {
			return nil, err
		}
		writer.pool = options.Pool
		writer.statement = statement
	}

	if options.Path != "" {
		// The directory must exist before the file is opened: a missing log
		// directory used to make the whole Gateway fail to start.
		if err := os.MkdirAll(filepath.Dir(options.Path), 0o755); err != nil {
			return nil, err
		}
		file, err := os.OpenFile(options.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return nil, err
		}
		writer.writers = []io.WriteCloser{file}
	}

	return writer, nil
}

// NewWriter creates an audit writer for one JSONL file. It is the file-only
// shorthand for New.
func NewWriter(path string) (*Writer, error) {
	return New(Options{Path: path})
}

// Write records an audit event. Errors are logged but never returned, because an
// audit failure must not fail the request.
//
// With a PostgreSQL sink the event is inserted first, and the JSONL file is
// written only when there is no database or the insert failed. Writing both on
// every event would double the volume and make the file useless as a fallback
// signal.
func (w *Writer) Write(event *contracts.AuditEvent) {
	w.lifecycle.RLock()
	defer w.lifecycle.RUnlock()
	if w.closed {
		return
	}
	if event.Timestamp == "" {
		event.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if event.Source == "" {
		event.Source = w.source
	}

	if w.pool != nil {
		err := w.insert(event)
		if err == nil {
			return
		}
		w.warnOnce("insert failed, falling back to the JSONL file", err)
	}
	if err := w.appendToFile(event); err != nil {
		slog.Warn("audit write failed", "error", err)
	}
}

// insert appends one event to the shared partitioned table.
func (w *Writer) insert(event *contracts.AuditEvent) error {
	args, err := contracts.AuditEventRow(event, w.source)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), w.timeout)
	defer cancel()
	_, err = w.pool.Exec(ctx, w.statement, args...)
	return err
}

// appendToFile writes one JSON line.
func (w *Writer) appendToFile(event *contracts.AuditEvent) error {
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	data = append(data, '\n')

	w.mu.Lock()
	defer w.mu.Unlock()
	for _, sink := range w.writers {
		if _, err := sink.Write(data); err != nil {
			return err
		}
	}
	return nil
}

// Close waits for accepted writes, then closes the file sinks and owned pool.
func (w *Writer) Close() error {
	w.lifecycle.Lock()
	defer w.lifecycle.Unlock()
	if w.closed {
		return w.closeErr
	}
	w.closed = true

	for _, sink := range w.writers {
		if err := sink.Close(); err != nil && w.closeErr == nil {
			w.closeErr = err
		}
	}
	w.writers = nil
	if w.pool != nil {
		w.pool.Close()
	}
	return w.closeErr
}

// warnOnce logs the first insert failure only; a broken database must not spam
// the log on every request (mirrors warnOnce in audit-log.ts).
func (w *Writer) warnOnce(message string, err error) {
	w.warnMu.Lock()
	defer w.warnMu.Unlock()
	if w.warned {
		return
	}
	w.warned = true
	slog.Warn("[audit] "+message, "error", err)
}
