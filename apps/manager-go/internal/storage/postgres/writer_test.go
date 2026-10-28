package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-platform/manager/internal/testfixture/pgwire"
)

func TestWriterOwnershipRejectsPoolAcquisitionAfterLoss(t *testing.T) {
	fixture := pgwire.New().Pool(t)
	cfg := fixture.Config()
	fixture.Close()
	lifetime, cancel := context.WithCancelCause(context.Background())
	defer cancel(context.Canceled)
	restrictWriter(cfg, lifetime)
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(context.Background()); err != nil {
		t.Fatalf("healthy ownership rejected: %v", err)
	}
	lost := errors.New("writer ownership lost")
	cancel(lost)
	// Cleanup deliberately uses an uncanceled request context. Ownership is an
	// independent boundary, including for WithoutCancel terminal-state writes.
	conn, err := pool.Acquire(context.Background())
	if conn != nil {
		conn.Release()
	}
	if !errors.Is(err, lost) {
		t.Fatalf("reused connection after ownership loss = %v", err)
	}
	if err := cfg.BeforeConnect(context.Background(), cfg.ConnConfig.Copy()); !errors.Is(err, lost) {
		t.Fatalf("new connection after ownership loss = %v", err)
	}
}

func TestStandalonePoolDoesNotRequireWriterOwnership(t *testing.T) {
	cfg, err := pgxpool.ParseConfig("postgres://user:pass@127.0.0.1/database")
	if err != nil {
		t.Fatal(err)
	}
	restrictWriter(cfg, nil)
	if cfg.BeforeConnect != nil || cfg.PrepareConn != nil {
		t.Fatal("a pool without a writer lifetime must keep its original behavior")
	}
}
