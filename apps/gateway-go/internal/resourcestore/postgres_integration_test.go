package resourcestore

import (
	"context"
	"fmt"
	"os"
	"strings"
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
	owners, err := second.Targets(ctx, entries[499].Key)
	if err != nil || len(owners) != 1 || owners[0] != (contracts.LearnedResourceOwner{ServerID: "s"}) {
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
	targetTable, _ := contracts.LearnedResourceTargetTable(table)
	runtime := []contracts.LearnedResourceEntry{
		{Key: entries[0].Key, ServerID: "s", PodID: "a", TargetID: strings.Repeat("a", 43), TTLMS: 60000},
		{Key: entries[0].Key, ServerID: "s", PodID: "b", TargetID: strings.Repeat("b", 43), TTLMS: 60000},
	}
	if err := first.Remember(ctx, runtime); err != nil {
		t.Fatal(err)
	}
	targets, err := second.Targets(ctx, runtime[0].Key)
	if err != nil || len(targets) != 2 || targets[1].PodID != "b" || targets[1].TargetID != runtime[1].TargetID {
		t.Fatalf("runtime bindings lost across stores: %v %v", targets, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE "+targetTable+" SET expires_at=now()-interval '1 minute' WHERE pod_id='a'"); err != nil {
		t.Fatal(err)
	}
	targets, err = second.Targets(ctx, runtime[0].Key)
	if err != nil || len(targets) != 1 || targets[0].PodID != "b" {
		t.Fatalf("independent runtime TTL lost: %v %v", targets, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE "+table+" SET expires_at=now()-interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	first.pruneIfDue(ctx, time.Now().Add(2*time.Minute))
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM "+table).Scan(&count); err != nil || count != 0 {
		t.Fatalf("rows after prune=%d err=%v", count, err)
	}
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM "+targetTable).Scan(&count); err != nil || count != 1 {
		t.Fatalf("runtime rows after prune=%d err=%v", count, err)
	}
	bulk := make([]contracts.LearnedResourceEntry, contracts.LearnedResourceMaxEntries)
	for index := range bulk {
		bulk[index] = contracts.LearnedResourceEntry{Key: fmt.Sprintf("%064x", index+10000), ServerID: "s", TargetID: strings.Repeat("c", 43), TTLMS: 60000}
	}
	if err := first.Remember(ctx, bulk); err != nil {
		t.Fatal(err)
	}
	first.pruneIfDue(ctx, time.Now().Add(4*time.Minute))
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM "+targetTable).Scan(&count); err != nil || count > contracts.LearnedResourceMaxEntries {
		t.Fatalf("runtime capacity budget exceeded: count=%d err=%v", count, err)
	}
}
