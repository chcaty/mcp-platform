package audit

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-platform/contracts"
)

func TestCloseReleasesTheOwnedPoolAndRejectsFurtherWrites(t *testing.T) {
	cfg, err := pgxpool.ParseConfig("postgres://user:pass@127.0.0.1/test?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	var attempts atomic.Int32
	cfg.BeforeConnect = func(context.Context, *pgx.ConnConfig) error {
		attempts.Add(1)
		return errors.New("test connection must not be opened")
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	writer, err := New(Options{Pool: pool})
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	writer.Write(&contracts.AuditEvent{Subject: "after-close", Action: "tool.call"})
	conn, err := pool.Acquire(context.Background())
	if conn != nil {
		conn.Release()
	}
	if err == nil || attempts.Load() != 0 {
		t.Fatalf("closed writer retained or reused its pool: err=%v, dial attempts=%d", err, attempts.Load())
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("repeat close: %v", err)
	}
}
