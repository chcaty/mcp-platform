package catalog

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

// WatchSources reports a change once a new service directory appears.
func TestWatchSourcesReportsChanges(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "first/Dockerfile", "FROM scratch\n")
	writeFixture(t, root, "first/mcp.yaml", "id: first\ndevelopment:\n  startCommand:\n    - run\n")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changes := make(chan []DiscoveredSource, 8)
	watcher, err := WatchSources(ctx, SourceWatchOptions{
		Root:     root,
		Interval: 20 * time.Millisecond,
		OnChange: func(sources []DiscoveredSource) {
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

	writeFixture(t, root, "second/Dockerfile", "FROM scratch\n")
	writeFixture(t, root, "second/mcp.yaml", "id: second\ndevelopment:\n  startCommand:\n    - run\n")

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
	watcher, err := WatchSources(ctx, SourceWatchOptions{
		Root: root, Interval: 20 * time.Millisecond, RetryInterval: 20 * time.Millisecond,
		OnChangeErr: func([]DiscoveredSource) error {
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
	writeFixture(t, root, "weather/mcp.yaml", "id: weather\n")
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

// The public API is fixed: other packages compile against exactly these
// signatures, so pin them at compile time.
var (
	_ func(Options) *Service                                                 = New
	_ func() string                                                          = PlatformSecretRef
	_ func(ScanOptions) (ScanResult, error)                                  = Scan
	_ func(string, string, contracts.McpRuntimeSpec) []contracts.McpEndpoint = ResolveEndpoints
	_ func(string) ([]DiscoveredSource, error)                               = DiscoverSources
	_ func(context.Context, SourceWatchOptions) (*SourceWatcher, error)      = WatchSources

	_ func(context.Context) error                                                          = (*Service)(nil).Load
	_ func(context.Context) ([]contracts.CatalogEntryView, error)                          = (*Service)(nil).List
	_ func(context.Context, string) (*contracts.CatalogEntryView, error)                   = (*Service)(nil).Get
	_ func(context.Context, string) (*CatalogEntry, error)                                 = (*Service)(nil).Entry
	_ func(context.Context, contracts.RepositorySpec) (*contracts.CatalogEntryView, error) = (*Service)(nil).Put
	_ func(context.Context, string) error                                                  = (*Service)(nil).Remove
	_ func(context.Context, []string) error                                                = (*Service)(nil).Sync
	_ func(string) string                                                                  = (*Service)(nil).CheckoutDirectory
	_ func(context.Context, string, string) (*contracts.CatalogMcp, error)                 = (*Service)(nil).FindMcp
	_ func() error                                                                         = (*SourceWatcher)(nil).Close

	_ = CatalogDocument{Version: 0, Repositories: nil, Checkouts: nil}
	_ = CatalogEntry{Spec: contracts.RepositorySpec{}, Checkout: nil, Mcps: nil, Error: ""}
	_ = Options{Root: "", Store: nil, RepositoryIDPattern: nil}
	_ = ScanOptions{RepoID: "", Commit: "", Root: "", DefaultImageNamespace: ""}
	_ = ScanIssue{Path: "", Message: ""}
	_ = ScanResult{Mcps: nil, Issues: nil}
	_ = DiscoveredSource{ID: "", Directory: "", ManifestPath: "", DisplayName: ""}
	_ = SourceWatchOptions{Root: "", Interval: 0, OnChange: nil}
)
