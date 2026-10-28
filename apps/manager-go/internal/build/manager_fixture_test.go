package build

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

// timestampTagPattern matches the docker-safe timestamp tag shape.
var timestampTagPattern = regexp.MustCompile(`^\d{8}-\d{6}-[0-9a-f-]{36}$`)

// fakeCatalog is an in-memory CatalogLookup.
type fakeCatalog struct {
	synced       []string
	resolvedRef  string
	syncErr      error
	entries      map[string]*contracts.CatalogMcp
	repositories map[string]*contracts.CatalogEntryView
	directories  map[string]string
}

func newFakeCatalog() *fakeCatalog {
	return &fakeCatalog{
		entries:      map[string]*contracts.CatalogMcp{},
		repositories: map[string]*contracts.CatalogEntryView{},
		directories:  map[string]string{},
	}
}

// Sync records the repositories a build asked to refresh. A build must sync
// before it resolves the entry, or it can compile a stale commit.
func (f *fakeCatalog) Sync(_ context.Context, ids []string) error {
	f.synced = append(f.synced, ids...)
	return f.syncErr
}

func (f *fakeCatalog) ResolveMCPAtRef(_ context.Context, repoID, mcpID, ref string) (*contracts.CatalogMcp, error) {
	f.resolvedRef = ref
	return f.entries[repoID+"/"+mcpID], f.syncErr
}

func (f *fakeCatalog) FindMCP(_ context.Context, repoID, mcpID string) (*contracts.CatalogMcp, error) {
	return f.entries[repoID+"/"+mcpID], nil
}

func (f *fakeCatalog) CheckoutDirectory(repoID string) string { return f.directories[repoID] }

func (f *fakeCatalog) Get(_ context.Context, repoID string) (*contracts.CatalogEntryView, error) {
	return f.repositories[repoID], nil
}

// fakeExecutor is an in-memory Executor that records the inputs it received.
type fakeExecutor struct {
	mu            sync.Mutex
	received      []ExecutionInput
	result        ExecutionResult
	missingDigest bool
	err           error
	gate          chan struct{}
	started       chan struct{}
}

func (f *fakeExecutor) Probe(_ context.Context) (BuildkitStatus, error) {
	return BuildkitStatus{Builder: "mcp-builder", Status: BuildkitOK, Detail: "driver: docker-container · status: running"}, nil
}

func (f *fakeExecutor) Build(ctx context.Context, input ExecutionInput, onLog func(string)) (ExecutionResult, error) {
	f.mu.Lock()
	f.received = append(f.received, input)
	f.mu.Unlock()
	if onLog != nil {
		onLog("[executor] building\n")
	}
	if f.started != nil {
		select {
		case f.started <- struct{}{}:
		default:
		}
	}
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return ExecutionResult{}, ctx.Err()
		}
	}
	if f.err != nil {
		return ExecutionResult{}, f.err
	}
	result := f.result
	if result.Digest == "" && !f.missingDigest {
		result.Digest = "sha256:" + strings.Repeat("a", 64)
	}
	return result, nil
}

func (f *fakeExecutor) inputs() []ExecutionInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ExecutionInput(nil), f.received...)
}

// newBuildStore creates a file-backed build document store in a temp dir.
func newBuildStore(t *testing.T) statestore.Store[Document] {
	t.Helper()
	return docstore.NewFile(filepath.Join(t.TempDir(), "builds.json"), DefaultDocument, NormalizeDocument)
}

// waitForBuildCondition polls until condition holds or the deadline passes.
func waitForBuildCondition(t *testing.T, description string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", description)
}
