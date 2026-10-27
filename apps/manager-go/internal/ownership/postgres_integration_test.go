package ownership

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MANAGER_TEST_POSTGRES_DSN must point to a dedicated test database. These tests use
// the real advisory-lock key and terminate their own ownership connection.
func TestPostgresOwnershipIntegration(t *testing.T) {
	url := os.Getenv("MANAGER_TEST_POSTGRES_DSN")
	if url == "" {
		t.Skip("MANAGER_TEST_POSTGRES_DSN is unset; a dedicated PostgreSQL database is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	session, err := acquirePostgres(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close(context.Background()) })
	for range 3 {
		if err := session.Check(ctx); err != nil {
			t.Fatalf("held advisory lock was not found in pg_locks: %v", err)
		}
	}
	if _, err := session.conn.Exec(ctx, "SELECT pg_advisory_unlock($1::int, $2::int)", writerNamespace, writerResource); err != nil {
		t.Fatal(err)
	}
	if err := session.Check(ctx); err == nil {
		t.Fatal("monitor accepted a session after its lock was released")
	}
	_ = session.Close(ctx)
	firstPath, secondPath := filepath.Join(t.TempDir(), ".manager.lock"), filepath.Join(t.TempDir(), ".manager.lock")
	first, err := Acquire(ctx, Options{Files: []string{firstPath}, DatabaseURL: url})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close() })
	if second, err := Acquire(ctx, Options{Files: []string{secondPath}, DatabaseURL: url}); !errors.Is(err, ErrInUse) {
		if second != nil {
			_ = second.Close()
		}
		t.Fatalf("second Manager with independent files = %v, want ErrInUse", err)
	}
	// A rejected database contender must also release its local lock.
	local, err := Acquire(ctx, Options{Files: []string{secondPath}})
	if err != nil {
		t.Fatal(err)
	}
	_ = local.Close()
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := Acquire(ctx, Options{Files: []string{secondPath}, DatabaseURL: url})
	if err != nil {
		t.Fatalf("ownership did not release on close: %v", err)
	}
	t.Cleanup(func() { _ = next.Close() })
	// Obtain the immutable backend PID before the monitor's first check. The
	// admin connection itself is never given the Manager advisory lock.
	pid := next.session.(*postgresSession).conn.PgConn().PID()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal("invalid test database configuration")
	}
	admin, err := pgx.ConnectConfig(ctx, cfg.ConnConfig.Copy())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close(context.Background()) }()
	var terminated bool
	if err := admin.QueryRow(ctx, "SELECT pg_terminate_backend($1)", pid).Scan(&terminated); err != nil || !terminated {
		t.Fatalf("terminate ownership backend: %v, terminated=%v", err, terminated)
	}
	select {
	case <-next.Context().Done():
	case <-ctx.Done():
		t.Fatal("terminated ownership connection did not stop the owner")
	}
	if cause := context.Cause(next.Context()); !errors.Is(cause, ErrLost) {
		t.Fatalf("terminated backend cause = %v", cause)
	}
	if local, err := Acquire(ctx, Options{Files: []string{secondPath}}); !errors.Is(err, ErrInUse) {
		if local != nil {
			_ = local.Close()
		}
		t.Fatalf("ownership loss released local state before worker shutdown: %v", err)
	}
}
