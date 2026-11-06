package postgres

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestReadOnlyOpenPostgresRejectsWritesAndAllowsInspection(t *testing.T) {
	dsn := os.Getenv("MANAGER_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("MANAGER_TEST_POSTGRES_DSN is not set (use a disposable PostgreSQL database)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := Open(ctx, dsn, OpenOptions{ReadOnly: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if _, err := db.CheckSchema(ctx); err != nil {
		t.Fatalf("read-only schema inspection failed: %v", err)
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	_, err = tx.Exec(ctx, "CREATE SCHEMA manager_diagnostic_must_not_write")
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "25006" {
		t.Fatalf("expected read_only_sql_transaction, got %v", err)
	}
}

// The schema name is fixed in production SQL. Give this test its own database
// so it can exercise first startup while other storage tests are running.
func newStartupTestDatabase(t *testing.T) *pgxpool.Config {
	t.Helper()
	dsn := os.Getenv("MANAGER_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("MANAGER_TEST_POSTGRES_DSN is not set (use a disposable PostgreSQL database)")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.Database = fmt.Sprintf("manager_startup_%d", time.Now().UnixNano())
	name := pgx.Identifier{config.ConnConfig.Database}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := admin.Exec(cleanup, "DROP DATABASE "+name); err != nil {
			t.Errorf("clean up test database: %v", err)
		}
	})
	return config
}

func TestManagerStartupLeavesRetiredTablesAlone(t *testing.T) {
	config := newStartupTestDatabase(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	open := func(readOnly bool) *DB {
		t.Helper()
		db, err := openPool(ctx, config.Copy(), OpenOptions{Strict: true, ReadOnly: readOnly})
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	oldTables := []string{"management_accounts", "management_account_mcps", "management_sessions", "schema_version", "release_versions"}
	fresh := open(false)
	defer fresh.Close()
	for _, table := range oldTables {
		exists, err := fresh.tableExists(ctx, "mcp_platform."+table)
		if err != nil || exists {
			t.Fatalf("fresh startup created obsolete table %s: exists=%t err=%v", table, exists, err)
		}
	}
	if diffs, err := fresh.CheckSchema(ctx); err != nil || len(diffs) != 0 {
		t.Fatalf("fresh platform schema: %v, err=%v", diffs, err)
	}
	// Keep a distinctive row in each historical table so any truncation or
	// re-creation during a subsequent startup is observable.
	for _, table := range oldTables {
		id := pgx.Identifier{"mcp_platform", table}.Sanitize()
		if _, err := fresh.Pool.Exec(ctx, "CREATE TABLE "+id+" (version integer); INSERT INTO "+id+" VALUES (1)"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fresh.Pool.Exec(ctx, "INSERT INTO mcp_platform.authorization_codes (id, payload) VALUES ('existing-code', '{}')"); err != nil {
		t.Fatal(err)
	}
	writer := open(false)
	writer.Close()
	reader := open(true)
	defer reader.Close()
	if diffs, err := reader.CheckSchema(ctx); err != nil || len(diffs) != 0 {
		t.Errorf("read-only inspection after upgrade: %v, err=%v", diffs, err)
	}
	for _, table := range oldTables {
		id := pgx.Identifier{"mcp_platform", table}.Sanitize()
		var versions []int
		if err := reader.Pool.QueryRow(ctx, "SELECT array_agg(version) FROM "+id).Scan(&versions); err != nil || len(versions) != 1 || versions[0] != 1 {
			t.Errorf("existing %s rows: versions=%v err=%v", table, versions, err)
		}
	}
	var present bool
	if err := reader.Pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM mcp_platform.authorization_codes WHERE id='existing-code')").Scan(&present); err != nil || !present {
		t.Errorf("existing authorization code: present=%t err=%v", present, err)
	}
}
