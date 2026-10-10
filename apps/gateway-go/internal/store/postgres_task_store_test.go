package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// fakeRow implements scannable for scanTaskRecord tests without a database.
type fakeRow struct {
	values []any
	err    error
}

func (r fakeRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	if len(dest) != len(r.values) {
		return errScanMismatch
	}
	for i, d := range dest {
		v := r.values[i]
		switch dd := d.(type) {
		case *string:
			if v == nil {
				return errScanMismatch
			}
			*dd = v.(string)
		case **string:
			*dd = nil
			if v != nil {
				s := v.(string)
				*dd = &s
			}
		case *[]byte:
			*dd = nil
			if v != nil {
				*dd = v.([]byte)
			}
		case *time.Time:
			if v == nil {
				return errScanMismatch
			}
			*dd = v.(time.Time)
		default:
			return errScanMismatch
		}
	}
	return nil
}

var (
	errScanFailed   = errors.New("scan failed")
	errScanMismatch = errors.New("unexpected scan destination")
)

func TestScanTaskRecordFull(t *testing.T) {
	t.Parallel()
	created := time.Date(2024, 5, 1, 10, 0, 0, 123456789, time.UTC)
	updated := created.Add(time.Minute)
	expires := created.Add(time.Hour)

	row := fakeRow{values: []any{
		"task-1", "srv-a", "pod-7", "deadbeef",
		"working", []byte(`{"progress":1}`), "an error",
		created, updated, expires,
	}}
	rec, err := scanTaskRecord(row)
	if err != nil {
		t.Fatalf("scanTaskRecord: %v", err)
	}
	if rec.TaskID != "task-1" || rec.SourceServerID != "srv-a" || rec.PodID != "pod-7" ||
		rec.OwnerHash != "deadbeef" || rec.Status != "working" || rec.Error != "an error" {
		t.Fatalf("scanned record mismatch: %+v", rec)
	}
	if rec.CreatedAt != created.Format(time.RFC3339Nano) ||
		rec.UpdatedAt != updated.Format(time.RFC3339Nano) ||
		rec.ExpiresAt != expires.Format(time.RFC3339Nano) {
		t.Fatalf("timestamps not formatted as RFC3339Nano: %+v", rec)
	}
	m, ok := rec.Result.(map[string]any)
	if !ok || m["progress"].(float64) != 1 {
		t.Fatalf("result JSON not decoded: %#v", rec.Result)
	}
}

func TestScanTaskRecordNullColumns(t *testing.T) {
	t.Parallel()
	now := time.Now()
	row := fakeRow{values: []any{
		"task-1", "srv-a", nil, "cafe",
		"completed", nil, nil,
		now, now, now,
	}}
	rec, err := scanTaskRecord(row)
	if err != nil {
		t.Fatalf("scanTaskRecord: %v", err)
	}
	if rec.PodID != "" || rec.Error != "" || rec.Result != nil {
		t.Fatalf("NULL columns must map to zero values: %+v", rec)
	}
}

func TestScanTaskRecordBadResultJSON(t *testing.T) {
	t.Parallel()
	now := time.Now()
	row := fakeRow{values: []any{
		"task-1", "srv-a", nil, "cafe",
		"completed", []byte("not json"), nil,
		now, now, now,
	}}
	rec, err := scanTaskRecord(row)
	if err != nil {
		t.Fatalf("scanTaskRecord: %v", err)
	}
	// Pinned: the json.Unmarshal error is discarded (postgres_task_store.go:241),
	// so malformed result JSON silently becomes a nil Result.
	if rec.Result != nil {
		t.Fatalf("bad result JSON must decode to nil Result, got %#v", rec.Result)
	}
}

func TestScanTaskRecordPropagatesScanError(t *testing.T) {
	t.Parallel()
	if _, err := scanTaskRecord(fakeRow{err: errScanFailed}); err == nil {
		t.Fatal("scan error must propagate")
	}
}

func TestNullStr(t *testing.T) {
	t.Parallel()
	if got := nullStr(""); got != nil {
		t.Fatalf("nullStr(\"\") = %v, want nil", got)
	}
	got := nullStr("x")
	if got == nil || *got != "x" {
		t.Fatalf("nullStr(x) = %v, want pointer to x", got)
	}
}

func TestNewPostgresTaskStoreRejectsBadConnString(t *testing.T) {
	t.Parallel()
	_, err := NewPostgresTaskStore(context.Background(), "://not-a-url", "", false)
	if err == nil || !strings.Contains(err.Error(), "parse connection string") {
		t.Fatalf("expected parse error, got %v", err)
	}
}

// TestNewPostgresTaskStoreLazyPool constructs a pool against an unreachable
// address. pgxpool creates no connection until first use (MinConns defaults to
// 0), so this stays fully offline; we only pin the constructor contract.
func TestNewPostgresTaskStoreLazyPool(t *testing.T) {
	t.Parallel()
	s, err := NewPostgresTaskStore(context.Background(),
		"postgres://user:pass@127.0.0.1:1/unreachable?connect_timeout=1", "", false)
	if err != nil {
		t.Fatalf("constructor must not dial: %v", err)
	}
	if s.table != taskRecordDefaultTable {
		t.Fatalf("default table = %q, want %q", s.table, taskRecordDefaultTable)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	custom, err := NewPostgresTaskStore(context.Background(),
		"postgres://user:pass@127.0.0.1:1/unreachable?connect_timeout=1", "my.tasks", false)
	if err != nil {
		t.Fatalf("constructor: %v", err)
	}
	defer custom.Close()
	if custom.table != "my.tasks" {
		t.Fatalf("custom table = %q, want my.tasks", custom.table)
	}
}
