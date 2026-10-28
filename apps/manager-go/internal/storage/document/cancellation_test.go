package document

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

func TestCanceledDocumentWritersDoNotWaitForAnotherCommit(t *testing.T) {
	for _, entity := range []bool{false, true} {
		t.Run(map[bool]string{false: "document", true: "entity"}[entity], func(t *testing.T) {
			store := NewFile("", newTestDoc, nil)
			if _, err := store.Load(t.Context()); err != nil {
				t.Fatal(err)
			}
			entered, release := make(chan struct{}), make(chan struct{})
			var releaseOnce sync.Once
			t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
			ownerDone := make(chan error, 1)
			go func() {
				_, err := store.Mutate(t.Context(), func(doc *testDoc) error {
					doc.Items["owner"] = testItem{Name: "committed"}
					close(entered)
					<-release
					return nil
				})
				ownerDone <- err
			}()
			<-entered
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			waiting, canceled := make(chan struct{}), make(chan error, 1)
			go func() {
				close(waiting)
				var err error
				if entity {
					_, err = statestore.MutateEntity(ctx, store, "Items", "canceled", func(*testItem) (*testItem, error) {
						t.Error("canceled entity callback executed")
						return &testItem{Name: "unexpected"}, nil
					})
				} else {
					_, err = store.Mutate(ctx, func(doc *testDoc) error {
						t.Error("canceled mutation callback executed")
						doc.Items["canceled"] = testItem{Name: "unexpected"}
						return nil
					})
				}
				canceled <- err
			}()
			<-waiting
			cancel()
			select {
			case err := <-canceled:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("writer cancellation = %v", err)
				}
			case <-time.After(time.Second):
				releaseOnce.Do(func() { close(release) })
				<-ownerDone
				<-canceled
				t.Fatal("canceled writer waited for the preceding commit")
			}
			if len(store.Get().Items) != 0 {
				t.Fatal("pending or canceled state was published")
			}
			releaseOnce.Do(func() { close(release) })
			if err := <-ownerDone; err != nil {
				t.Fatal(err)
			}
			if got := store.Get().Items; len(got) != 1 || got["owner"].Name != "committed" {
				t.Fatalf("committed state=%v", got)
			}
		})
	}
}

type blockingLoadBackend struct {
	documentBackend[testDoc]
	entered chan struct{}
	release chan struct{}
}

func (b *blockingLoadBackend) load(ctx context.Context) (testDoc, error) {
	close(b.entered)
	<-b.release
	return b.documentBackend.load(ctx)
}

func TestCanceledDocumentLoadDoesNotWaitForInFlightLoad(t *testing.T) {
	store := NewFile("", newTestDoc, nil)
	blocker := &blockingLoadBackend{documentBackend: store.backend, entered: make(chan struct{}), release: make(chan struct{})}
	store.backend = blocker
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(blocker.release) }) })
	ownerDone := make(chan error, 1)
	go func() { _, err := store.Load(t.Context()); ownerDone <- err }()
	<-blocker.entered
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	done := make(chan error, 1)
	go func() { _, err := store.Load(ctx); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("load cancellation=%v", err)
		}
	case <-time.After(time.Second):
		releaseOnce.Do(func() { close(blocker.release) })
		<-ownerDone
		<-done
		t.Fatal("canceled load waited for backend I/O")
	}
	if store.Loaded() {
		t.Fatal("in-flight backend result published prematurely")
	}
	releaseOnce.Do(func() { close(blocker.release) })
	if err := <-ownerDone; err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cached load ignored cancellation: %v", err)
	}
}
