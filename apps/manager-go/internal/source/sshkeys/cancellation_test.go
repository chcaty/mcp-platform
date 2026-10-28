package sshkeys

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-platform/manager/internal/testfixture/pgwire"
)

var keyOperations = []struct {
	name string
	run  func(context.Context, *Store) error
}{
	{"platform path", func(ctx context.Context, s *Store) error { _, err := s.EnsurePrivateKeyPath(ctx); return err }},
	{"platform public key", func(ctx context.Context, s *Store) error { _, err := s.PublicKey(ctx); return err }},
	{"repository path", func(ctx context.Context, s *Store) error { _, err := s.RepositoryKeyPath(ctx, "repo"); return err }},
	{"repository key", func(ctx context.Context, s *Store) error { _, err := s.RepositoryKey(ctx, "repo"); return err }},
	{"ensure repository key", func(ctx context.Context, s *Store) error { _, err := s.EnsureRepositoryKey(ctx, "repo"); return err }},
	{"rotate repository key", func(ctx context.Context, s *Store) error {
		_, err := s.RegenerateRepositoryKey(ctx, "repo")
		return err
	}},
}

func TestKeyOperationsCancelWhileDatabasePoolIsBusy(t *testing.T) {
	for _, operation := range keyOperations {
		t.Run(operation.name, func(t *testing.T) {
			pool := pgwire.New().Pool(t)
			var held []*pgxpool.Conn
			for range pool.Config().MaxConns {
				conn, err := pool.Acquire(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				held = append(held, conn)
			}
			release := sync.OnceFunc(func() {
				for _, conn := range held {
					conn.Release()
				}
			})
			defer release()
			store := New(Options{Root: t.TempDir(), Pool: pool})
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()
			result := make(chan error, 1)
			go func() { result <- operation.run(ctx, store) }()
			select {
			case err := <-result:
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("error = %v, want request deadline", err)
				}
			case <-time.After(time.Second):
				release()
				<-result
				t.Fatal("SSH key operation ignored cancellation while waiting for PostgreSQL")
			}
		})
	}
}

func TestKeyOperationsCancelWhileStoreIsBusy(t *testing.T) {
	for _, operation := range keyOperations {
		t.Run(operation.name, func(t *testing.T) {
			store := New(Options{Root: t.TempDir()})
			if err := store.gate.Acquire(t.Context(), 1); err != nil {
				t.Fatal(err)
			}
			release := sync.OnceFunc(func() { store.gate.Release(1) })
			defer release()
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()
			result := make(chan error, 1)
			go func() { result <- operation.run(ctx, store) }()
			select {
			case err := <-result:
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("error = %v, want request deadline", err)
				}
			case <-time.After(time.Second):
				release()
				<-result
				t.Fatal("SSH key operation ignored cancellation while waiting for another key operation")
			}
		})
	}
}
