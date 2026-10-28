package control

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestCloseWaitsForSynchronousLKGApplication(t *testing.T) {
	manager := newFakeManager(t)
	client := newTestClient(t, manager.srv.URL, filepath.Join(t.TempDir(), "lkg.json"), time.Second)
	snapshot := snapshotFor(t, 1, "route")
	if err := client.persistLKG(&snapshot); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	started := make(chan error, 1)
	go func() {
		started <- client.Start(context.Background(), func(*contracts.RoutesDocument) error { close(entered); <-release; return nil })
	}()
	<-entered
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := client.CloseContext(ctx)
	close(release)
	<-started
	if finishErr := client.CloseContext(t.Context()); finishErr != nil {
		t.Fatal(finishErr)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("CloseContext returned %v while LKG callback was still using resources", err)
	}
}

func TestControlClientRejectsRepeatedStart(t *testing.T) {
	manager := newFakeManager(t)
	client := newTestClient(t, manager.srv.URL, filepath.Join(t.TempDir(), "lkg.json"), time.Second)
	if err := client.Start(t.Context(), func(*contracts.RoutesDocument) error { return nil }); err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.Start(t.Context(), func(*contracts.RoutesDocument) error { return nil }); err == nil {
		t.Error("second Start unexpectedly succeeded")
	}
}
