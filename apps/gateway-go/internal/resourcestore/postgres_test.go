package resourcestore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mcp-platform/contracts"
)

type learnedDBStub struct {
	mu           sync.Mutex
	catalogCalls int
	failCatalog  bool
	execSQL      []string
	execArgs     [][]any
}

type catalogRow struct {
	value string
	err   error
}

func (row catalogRow) Scan(destinations ...any) error {
	if row.err != nil {
		return row.err
	}
	if len(destinations) != 1 {
		return errors.New("expected one catalog column")
	}
	destination, ok := destinations[0].(**string)
	if !ok {
		return errors.New("expected a nullable table name")
	}
	*destination = &row.value
	return nil
}

func (d *learnedDBStub) QueryRow(context.Context, string, ...any) pgx.Row {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.catalogCalls++
	if d.failCatalog {
		d.failCatalog = false
		return catalogRow{err: errors.New("transient catalog failure")}
	}
	return catalogRow{value: "mcp_platform.learned_resource"}
}
func (d *learnedDBStub) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.execSQL = append(d.execSQL, sql)
	d.execArgs = append(d.execArgs, args)
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}
func (d *learnedDBStub) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errors.New("unused")
}
func (d *learnedDBStub) Close() {}

func TestLearnedSchemaRecoversAfterTransientFailure(t *testing.T) {
	now := time.Now()
	db := &learnedDBStub{failCatalog: true}
	s := &Postgres{pool: db, table: "mcp_platform.learned_resource", ensureSchema: true, clock: func() time.Time { return now }}
	if err := s.ensureReady(t.Context()); err == nil {
		t.Fatal("first failure hidden")
	}
	if err := s.ensureReady(t.Context()); err == nil {
		t.Fatal("retry backoff must retain error")
	}
	if db.catalogCalls != 1 {
		t.Fatal("backoff did not suppress repeated catalog query")
	}
	now = now.Add(2 * time.Second)
	if err := s.ensureReady(t.Context()); err != nil {
		t.Fatalf("store remains poisoned: %v", err)
	}
	if err := s.ensureReady(t.Context()); err != nil || db.catalogCalls != 2 {
		t.Fatalf("ready state not cached: calls=%d err=%v", db.catalogCalls, err)
	}
}

func TestLearnedRememberUsesBatchUpserts(t *testing.T) {
	db := &learnedDBStub{}
	now := time.Now()
	s := &Postgres{pool: db, table: "mcp_platform.learned_resource", clock: func() time.Time { return now }, insertChunkSize: 100, lastPrune: now, pruneInterval: time.Minute}
	entries := make([]contracts.LearnedResourceEntry, 501)
	for i := range entries {
		entries[i] = contracts.LearnedResourceEntry{Key: fmt.Sprintf("%064x", i), ServerID: "s", TTLMS: 1000}
	}
	entries = append(entries, contracts.LearnedResourceEntry{Key: entries[0].Key, ServerID: "s", TTLMS: 2000})
	if err := s.Remember(t.Context(), entries); err != nil {
		t.Fatal(err)
	}
	if len(db.execSQL) != 6 {
		t.Fatalf("round trips=%d, want 6 for 501 unique rows", len(db.execSQL))
	}
	if !strings.Contains(db.execSQL[0], "ON CONFLICT") || len(db.execArgs[0]) != 300 {
		t.Fatalf("first batch: sql=%s args=%d", db.execSQL[0], len(db.execArgs[0]))
	}
	if expiry := db.execArgs[0][2].(time.Time); !expiry.Equal(now.Add(2 * time.Second)) {
		t.Fatalf("duplicate longest TTL lost: %v", expiry)
	}
}

func TestLearnedPruneIsConcurrentAndBounded(t *testing.T) {
	db := &learnedDBStub{}
	now := time.Now()
	s := &Postgres{pool: db, table: "mcp_platform.learned_resource", pruneInterval: time.Minute}
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() { s.pruneIfDue(t.Context(), now) })
	}
	wg.Wait()
	if len(db.execSQL) != 1 {
		t.Fatalf("prunes=%d", len(db.execSQL))
	}
	if !strings.Contains(db.execSQL[0], "LIMIT") || !strings.Contains(db.execSQL[0], "SKIP LOCKED") {
		t.Fatalf("unbounded/concurrent cleanup: %s", db.execSQL[0])
	}
}
