package source

import (
	"context"
	"errors"
	"testing"
	"time"

	testfiles "github.com/mcp-platform/manager/internal/testfixture/files"
)

func TestWatchOnDirtyTakesPrecedenceAndReceivesCancellation(t *testing.T) {
	root := t.TempDir()
	started, stopped, discovered := make(chan struct{}), make(chan struct{}), make(chan struct{}, 1)
	watcher, err := Watch(context.Background(), WatchOptions{
		Root: root, Interval: 10 * time.Millisecond,
		OnDirty: func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			close(stopped)
			return ctx.Err()
		},
		OnChangeErr: func([]LocalService) error {
			discovered <- struct{}{}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = watcher.Close() })
	testfiles.Write(t, root, "main.go", "package main\n")
	select {
	case <-started:
	case <-discovered:
		t.Fatal("OnChangeErr ran despite OnDirty being configured")
	case <-time.After(5 * time.Second):
		t.Fatal("OnDirty was not called")
	}
	if err := watcher.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("closing the watcher did not cancel the callback")
	}
}

func TestWatchOnDirtyRetriesAfterCallbackCompletes(t *testing.T) {
	root := t.TempDir()
	const retry = 60 * time.Millisecond
	started, released := make(chan struct{}), make(chan struct{})
	returned, retried := make(chan time.Time, 1), make(chan time.Time, 1)
	attempt := 0
	watcher, err := Watch(context.Background(), WatchOptions{
		Root: root, Interval: 10 * time.Millisecond, RetryInterval: retry,
		OnDirty: func(ctx context.Context) error {
			attempt++
			if attempt == 1 {
				close(started)
				select {
				case <-released:
				case <-ctx.Done():
					return ctx.Err()
				}
				returned <- time.Now()
				return errors.New("temporary failure")
			}
			retried <- time.Now()
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = watcher.Close() })
	testfiles.Write(t, root, "main.go", "package main\n")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("OnDirty was not called")
	}
	// A slow callback must still get the full retry delay after returning.
	<-time.After(2 * retry)
	close(released)
	select {
	case at := <-retried:
		if elapsed := at.Sub(<-returned); elapsed < retry {
			t.Fatalf("retry happened %s after failure, want at least %s", elapsed, retry)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("failed callback was not retried without another file change")
	}
}
