package control

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestCloseContextHonorsDeadlineWhileSnapshotIsApplying(t *testing.T) {
	manager := newFakeManager(t)
	manager.publish(snapshotFor(t, 1, "server"))
	client := newTestClient(t, manager.srv.URL, filepath.Join(t.TempDir(), "lkg.json"), time.Second)
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	if err := client.Start(context.Background(), func(*contracts.RoutesDocument) error {
		close(entered)
		<-release
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("snapshot callback did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := client.CloseContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("close during apply = %v, want deadline", err)
	}
	unblock()
	ctx, finish := context.WithTimeout(context.Background(), time.Second)
	defer finish()
	if err := client.CloseContext(ctx); err != nil {
		t.Fatal(err)
	}
}
