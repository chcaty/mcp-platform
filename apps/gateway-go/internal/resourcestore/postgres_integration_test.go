package resourcestore

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-platform/contracts"
)

// Opt-in only: the DSN must point to a disposable test database. Every run uses
// a fresh schema and removes only that schema. No production DSN is consulted.
func TestLearnedResourcePostgresIntegration(t *testing.T) {
	dsn := os.Getenv("GATEWAY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_POSTGRES_DSN is not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	schema := fmt.Sprintf("gw_test_%x", time.Now().UnixNano())
	table := schema + ".learned_resource"
	defer func() {
		clean, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := pool.Exec(clean, "DROP SCHEMA IF EXISTS "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	}()
	first, err := NewPostgres(ctx, PostgresOptions{ConnectionString: dsn, Table: table, EnsureSchema: true})
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if err := first.ensureReady(cancelled); err == nil {
		t.Fatal("cancelled catalog lookup should fail")
	}
	time.Sleep(1100 * time.Millisecond)
	entries := make([]contracts.LearnedResourceEntry, 500)
	for i := range entries {
		entries[i] = contracts.LearnedResourceEntry{Key: fmt.Sprintf("%064x", i), ServerID: "s", TTLMS: 60000}
	}
	started := time.Now()
	if err := first.Remember(ctx, entries); err != nil {
		t.Fatal(err)
	}
	t.Logf("500 resource upserts: %s", time.Since(started))
	second, err := NewPostgres(ctx, PostgresOptions{ConnectionString: dsn, Table: table, EnsureSchema: true})
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	owners, err := second.Owners(ctx, entries[499].Key)
	if err != nil || len(owners) != 1 || owners[0] != "s" {
		t.Fatalf("cross-instance immediate read: owners=%v err=%v", owners, err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := first.Remember(ctx, entries[:100]); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	var count int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM "+table).Scan(&count); err != nil || count != 500 {
		t.Fatalf("rows=%d err=%v", count, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE "+table+" SET expires_at=now()-interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	first.pruneIfDue(ctx, time.Now().Add(2*time.Minute))
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM "+table).Scan(&count); err != nil || count != 0 {
		t.Fatalf("rows after prune=%d err=%v", count, err)
	}
}
