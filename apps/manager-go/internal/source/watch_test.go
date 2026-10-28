package source

import (
	"context"
	"fmt"
	"testing"
	"time"

	testfiles "github.com/mcp-platform/manager/internal/testfixture/files"
)

// Watch reports a change once a new service directory appears.
func TestWatchSourcesReportsChanges(t *testing.T) {
	root := t.TempDir()
	testfiles.Write(t, root, "first/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, root, "first/mcp.yaml", "id: first\ndevelopment:\n  startCommand:\n    - run\n")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changes := make(chan []LocalService, 8)
	watcher, err := Watch(ctx, WatchOptions{
		Root:     root,
		Interval: 20 * time.Millisecond,
		OnChange: func(sources []LocalService) {
			select {
			case changes <- sources:
			default:
			}
		},
	})
	if err != nil {
		t.Fatalf("WatchSources: %v", err)
	}
	defer func() {
		if err := watcher.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	testfiles.Write(t, root, "second/Dockerfile", "FROM scratch\n")
	testfiles.Write(t, root, "second/mcp.yaml", "id: second\ndevelopment:\n  startCommand:\n    - run\n")

	deadline := time.After(5 * time.Second)
	for {
		select {
		case sources := <-changes:
			if len(sources) == 2 {
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for the source watcher to report the new service")
		}
	}
}

func TestWatchSourcesRetriesFailedReconcileWithoutAnotherChange(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	attempts := make(chan int, 3)
	count := 0
	watcher, err := Watch(ctx, WatchOptions{
		Root: root, Interval: 20 * time.Millisecond, RetryInterval: 20 * time.Millisecond,
		OnChangeErr: func([]LocalService) error {
			count++
			attempts <- count
			if count == 1 {
				return fmt.Errorf("temporary failure")
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()
	testfiles.Write(t, root, "weather/mcp.yaml", "id: weather\n")
	for want := 1; want <= 2; want++ {
		select {
		case got := <-attempts:
			if got != want {
				t.Fatalf("attempt = %d, want %d", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for attempt %d", want)
		}
	}
}
