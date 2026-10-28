package node

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/gateway/internal/config"
)

func TestAuditDatabaseProbeHonorsConnectTimeout(t *testing.T) {
	address, stop := silentPostgres(t)
	cfg := &config.Config{
		DatabaseURL:       "postgres://user:pass@" + address + "/test?sslmode=disable",
		AuditStoreEnabled: true, AuditPath: filepath.Join(t.TempDir(), "audit.jsonl"),
		ConnectTimeout: 20 * time.Millisecond,
	}
	type result struct {
		node *Node
		err  error
	}
	done := make(chan result, 1)
	go func() { n, err := New(cfg); done <- result{n, err} }()
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("optional audit failure should retain the file fallback: %v", got.err)
		}
		_ = got.node.Close(context.Background())
	case <-time.After(time.Second):
		stop()
		got := <-done
		if got.node != nil {
			_ = got.node.Close(context.Background())
		}
		t.Fatal("audit initialization ignored the configured connection timeout")
	}
}

func TestCanceledInitializationDoesNotCreateAuditFiles(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	n, err := NewWithContext(ctx, &config.Config{AuditPath: path})
	if n != nil {
		_ = n.Close(context.Background())
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled initialization = %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled initialization created an audit sink: %v", err)
	}
}

func TestInitializationCancellationInterruptsDatabaseHandshake(t *testing.T) {
	address, _ := silentPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	n, err := NewWithContext(ctx, &config.Config{
		DatabaseURL:       "postgres://user:pass@" + address + "/test?sslmode=disable",
		AuditStoreEnabled: true, ConnectTimeout: time.Hour,
	})
	if n != nil {
		_ = n.Close(context.Background())
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("canceled database handshake = %v", err)
	}
}

func TestStartRejectsRepeatedAndClosedNode(t *testing.T) {
	n := newTestNode(t, nil)
	if err := n.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := n.Start(context.Background()); err == nil {
		t.Fatal("repeated Start succeeded")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := n.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := n.Start(context.Background()); err == nil {
		t.Fatal("closed Node restarted")
	}
}

func silentPostgres(t *testing.T) (string, func()) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var connections []net.Conn
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			connections = append(connections, conn)
			mu.Unlock()
		}
	}()
	stop := sync.OnceFunc(func() {
		_ = listener.Close()
		<-done
		mu.Lock()
		defer mu.Unlock()
		for _, conn := range connections {
			_ = conn.Close()
		}
	})
	t.Cleanup(stop)
	return listener.Addr().String(), stop
}
