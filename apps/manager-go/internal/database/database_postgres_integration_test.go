package database

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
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
