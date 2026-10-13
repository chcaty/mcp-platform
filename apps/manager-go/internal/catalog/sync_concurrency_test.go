package catalog

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/catalog/gitrepo"
	"github.com/mcp-platform/manager/internal/database"
)

// publicationBarrier pauses before persistence, without holding the store lock.
// This exposes a late sync publication racing with repository deletion.
type publicationBarrier struct {
	database.StateStore[CatalogDocument]
	blocked          atomic.Bool
	started, release chan struct{}
}

type snapshotBarrier struct {
	database.StateStore[CatalogDocument]
	blocked          atomic.Bool
	started, release chan struct{}
}

func (s *snapshotBarrier) Load(ctx context.Context) (CatalogDocument, error) {
	document, err := s.StateStore.Load(ctx)
	if s.blocked.CompareAndSwap(false, true) {
		close(s.started)
		<-s.release
	}
	return document, err
}

func TestSyncRechecksConfigurationAfterSnapshot(t *testing.T) {
	git := failingGit()
	service, store := seededSyncService(t, git)
	barrier := &snapshotBarrier{StateStore: store, started: make(chan struct{}), release: make(chan struct{})}
	service.store = barrier
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(barrier.release) }) }
	defer release()
	done := make(chan error, 1)
	go func() { done <- service.Sync(context.Background(), nil) }()
	select {
	case <-barrier.started:
	case <-time.After(2 * time.Second):
		t.Fatal("sync did not read its snapshot")
	}
	spec := store.Get().Repositories["repo"]
	spec.Enabled = false
	if _, err := service.Put(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("sync remained blocked")
	}
	// The repository was disabled after the snapshot was read: the sync must not
	// have reached Git for it.
	if git.cloned != 0 || git.fetched != 0 {
		t.Fatal("sync used a stale enabled specification")
	}
}

func TestCanceledPutDoesNotChangeConfigurationWhileWaiting(t *testing.T) {
	service, store := seededSyncService(t, failingGit())
	started, release, ownerDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ownerDone)
		_ = service.locks.Run(service.CheckoutDirectory("repo"), func() error { close(started); <-release; return nil })
	}()
	<-started
	defer func() { close(release); <-ownerDone }()
	spec := store.Get().Repositories["repo"]
	spec.Enabled = false
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := service.Put(ctx, spec); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v", err)
	}
	if !store.Get().Repositories["repo"].Enabled {
		t.Fatal("canceled waiter changed repository configuration")
	}
}

func (s *publicationBarrier) Mutate(ctx context.Context, mutate func(*CatalogDocument) error) (CatalogDocument, error) {
	if s.blocked.CompareAndSwap(false, true) {
		close(s.started)
		<-s.release
	}
	return s.StateStore.Mutate(ctx, mutate)
}

// seededSyncService builds a catalog service with one enabled repository and a
// replaced Git implementation. A nil implementation becomes one that fails on
// every operation, so a test that reaches Git by accident is reported instead of
// quietly hitting the network.
func seededSyncService(t *testing.T, git gitrepo.Opener) (*Service, database.StateStore[CatalogDocument]) {
	t.Helper()
	if git == nil {
		git = failingGit()
	}
	store := database.NewFileDocStore[CatalogDocument]("", NewCatalogDocument, NormalizeCatalogDocument)
	ctx := context.Background()
	if _, err := store.Load(ctx); err != nil {
		t.Fatal(err)
	}
	spec := contracts.RepositorySpec{ID: "repo", URL: "https://example.com/repo.git", Ref: "main", Auth: contracts.RepositoryAuthHTTPSToken, Enabled: true}
	if _, err := store.Mutate(ctx, func(d *CatalogDocument) error {
		d.Repositories[spec.ID] = spec
		d.Checkouts[spec.ID] = CatalogEntry{Spec: spec, Error: "previous state"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	service := New(Options{Root: filepath.Join(t.TempDir(), "repositories"), Store: store, Git: git})
	return service, store
}

func TestSyncCancellationKeepsPreviousState(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	git := newFakeGit()
	git.onFetch = cancel
	service, store := seededSyncService(t, git)
	if err := service.Sync(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
	if got := store.Get().Checkouts["repo"].Error; got != "previous state" {
		t.Fatalf("state overwritten: %q", got)
	}
}

func TestFailedSyncKeepsLastSuccessfulCatalog(t *testing.T) {
	git := newFakeGit()
	git.cloned = 1
	git.remoteURL = "https://example.com/repo.git"
	git.fetchErr = errors.New("remote temporarily unavailable")
	service, store := seededSyncService(t, git)
	ctx := context.Background()
	spec := store.Get().Repositories["repo"]
	if _, err := store.Mutate(ctx, func(document *CatalogDocument) error {
		document.Checkouts["repo"] = CatalogEntry{
			Spec:     spec,
			Checkout: &contracts.RepositoryCheckout{Commit: fakeCommit, SyncedAt: "2025-01-01T00:00:00Z"},
			Mcps:     map[string]contracts.CatalogMcp{"svc": {RepoID: "repo", ID: "svc", Commit: fakeCommit}},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := service.Sync(ctx, []string{"repo"}); err != nil {
		t.Fatal(err)
	}
	entry, err := service.Entry(ctx, "repo")
	if err != nil {
		t.Fatal(err)
	}
	if entry.Checkout.Commit != fakeCommit || len(entry.Mcps) != 1 || entry.Error == "" {
		t.Fatalf("failed sync erased the last good catalog or hid its error: %+v", entry)
	}
}

func TestRemoveWaitsForSyncPublication(t *testing.T) {
	git := newFakeGit()
	git.fetchErr = errors.New("offline")
	service, store := seededSyncService(t, git)
	barrier := &publicationBarrier{StateStore: store, started: make(chan struct{}), release: make(chan struct{})}
	service.store = barrier
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(barrier.release) }) }
	defer release()
	synced := make(chan error, 1)
	go func() { synced <- service.Sync(context.Background(), nil) }()
	select {
	case <-barrier.started:
	case <-time.After(2 * time.Second):
		t.Fatal("sync did not reach publication")
	}
	removed := make(chan error, 1)
	go func() { removed <- service.Remove(context.Background(), "repo") }()
	select {
	case err := <-removed:
		t.Fatalf("remove passed an unpublished sync: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	release()
	for _, done := range []<-chan error{synced, removed} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("repository operation remained blocked")
		}
	}
	if _, ok := store.Get().Checkouts["repo"]; ok {
		t.Fatal("deleted checkout was resurrected")
	}
	if _, ok := store.Get().Repositories["repo"]; ok {
		t.Fatal("repository was not removed")
	}
}
