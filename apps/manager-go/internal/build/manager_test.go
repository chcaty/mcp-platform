package build

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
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

func (f *fakeCatalog) FindMcp(_ context.Context, repoID, mcpID string) (*contracts.CatalogMcp, error) {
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
func newBuildStore(t *testing.T) database.StateStore[BuildsDocument] {
	t.Helper()
	return database.NewFileDocStore(filepath.Join(t.TempDir(), "builds.json"), CreateDefaultBuilds, NormalizeBuildsDocument)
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

func TestTimestampTag(t *testing.T) {
	cases := []struct {
		name string
		at   time.Time
		want string
	}{
		{"utc", time.Date(2025, 9, 7, 19, 33, 12, 0, time.UTC), "20250907-193312"},
		{"local offset", time.Date(2025, 1, 2, 3, 4, 5, 0, time.FixedZone("UTC+8", 8*3600)), "20250102-030405"},
		{"midnight", time.Date(2024, 12, 31, 0, 0, 0, 0, time.UTC), "20241231-000000"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := TimestampTag(testCase.at); got != testCase.want {
				t.Fatalf("TimestampTag(%s) = %q, want %q", testCase.at, got, testCase.want)
			}
		})
	}
}

func TestImageTags(t *testing.T) {
	cases := []struct {
		name     string
		declared []string
		stamp    string
		want     []string
	}{
		{"stamp only", nil, "20250907-193312", []string{"20250907-193312"}},
		{"stamp plus declared", []string{"stable", "v1"}, "stamp", []string{"stamp", "stable", "v1"}},
		{"deduplicates declared", []string{"a", "b", "a"}, "stamp", []string{"stamp", "a", "b"}},
		{"declared stamp is not repeated", []string{"stamp", "b"}, "stamp", []string{"stamp", "b"}},
		{"no stamp", []string{"a"}, "", []string{"a"}},
		{"nothing at all", nil, "", []string{}},
		{"latest is only kept when declared", []string{"latest"}, "stamp", []string{"stamp", "latest"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := ImageTags(testCase.declared, testCase.stamp)
			if !reflect.DeepEqual(got, testCase.want) {
				t.Fatalf("ImageTags(%v, %q) = %v, want %v", testCase.declared, testCase.stamp, got, testCase.want)
			}
		})
	}
}

func TestNewManagerDefaults(t *testing.T) {
	t.Setenv("IMAGE_BUILDER", "")
	t.Setenv("MCP_BUILD_PUSH_RETRIES", "")
	t.Setenv("MCP_BUILD_PUSH_RETRY_DELAY_MS", "")
	manager := NewManager(ManagerOptions{})
	if manager.BuilderName() != "mcp-builder" {
		t.Fatalf("BuilderName() = %q, want mcp-builder", manager.BuilderName())
	}
	if manager.queue.Concurrency() != 1 {
		t.Fatalf("concurrency = %d, want 1", manager.queue.Concurrency())
	}
	if manager.pushRetries != 2 {
		t.Fatalf("pushRetries = %d, want 2", manager.pushRetries)
	}
	if manager.pushRetryDelayMs != 3000 {
		t.Fatalf("pushRetryDelayMs = %d, want 3000", manager.pushRetryDelayMs)
	}

	t.Setenv("IMAGE_BUILDER", "custom-builder")
	t.Setenv("MCP_BUILD_PUSH_RETRIES", "5")
	t.Setenv("MCP_BUILD_PUSH_RETRY_DELAY_MS", "25")
	fromEnv := NewManager(ManagerOptions{})
	if fromEnv.BuilderName() != "custom-builder" || fromEnv.pushRetries != 5 || fromEnv.pushRetryDelayMs != 25 {
		t.Fatalf("environment defaults not applied: builder=%q retries=%d delay=%d",
			fromEnv.BuilderName(), fromEnv.pushRetries, fromEnv.pushRetryDelayMs)
	}

	explicit := NewManager(ManagerOptions{Builder: "explicit", Concurrency: 3, PushRetries: 1, PushRetryDelayMs: 10})
	if explicit.BuilderName() != "explicit" || explicit.queue.Concurrency() != 3 || explicit.pushRetries != 1 || explicit.pushRetryDelayMs != 10 {
		t.Fatalf("explicit options not applied: builder=%q concurrency=%d retries=%d delay=%d",
			explicit.BuilderName(), explicit.queue.Concurrency(), explicit.pushRetries, explicit.pushRetryDelayMs)
	}
}

func TestStatusReportsBuilderAndMissingExecutor(t *testing.T) {
	ctx := context.Background()
	manager := NewManager(ManagerOptions{Executor: &fakeExecutor{}})
	status, err := manager.Status(ctx)
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	if status.Status != BuildkitOK || status.Builder != "mcp-builder" {
		t.Fatalf("Status() = %+v, want an ok mcp-builder", status)
	}
	if status.Detail == "" {
		t.Fatal("Status() must report the builder detail line")
	}

	if _, err := NewManager(ManagerOptions{}).Status(ctx); err == nil {
		t.Fatal("Status() without an executor should fail")
	}
}

func TestTriggerQueuesJobAndCompletesBuild(t *testing.T) {
	t.Setenv("IMAGE_BUILDER", "")
	t.Setenv("MCP_BUILD_PUSH_RETRIES", "")
	t.Setenv("MCP_BUILD_PUSH_RETRY_DELAY_MS", "")
	ctx := context.Background()

	catalog := newFakeCatalog()
	catalog.entries["repo/mcp"] = &contracts.CatalogMcp{
		RepoID:          "repo",
		ID:              "mcp",
		Commit:          "abc123",
		SourceRevision:  "rev-1",
		Subdir:          "services/mcp",
		ImageRepository: "registry.example.test/mcp",
		ImageTags:       []string{"stable", "v1"},
	}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{Spec: contracts.RepositorySpec{
		ID:        "repo",
		URL:       "https://example.test/repo.git",
		Auth:      contracts.RepositoryAuthHTTPSToken,
		Ref:       "main",
		SecretRef: "env:GIT_TOKEN",
		Username:  "bot",
	}}
	catalog.directories["repo"] = "/checkouts/repo"

	executor := &fakeExecutor{result: ExecutionResult{Digest: "sha256:" + strings.Repeat("d", 64)}}
	logDirectory := filepath.Join(t.TempDir(), "logs")
	manager := NewManager(ManagerOptions{
		Store:        newBuildStore(t),
		Catalog:      catalog,
		LogDirectory: logDirectory,
		Executor:     executor,
		Concurrency:  1,
	})

	job, err := manager.Trigger(ctx, "repo", "mcp", "")
	if err != nil {
		t.Fatalf("Trigger() error = %v", err)
	}
	if job.Phase != contracts.BuildQueued {
		t.Fatalf("Trigger() phase = %q, want queued", job.Phase)
	}
	if job.ID == "" {
		t.Fatal("Trigger() did not assign a job id")
	}
	// `ref` mirrors the TypeScript trigger: empty unless the caller passed one.
	// The resolved commit lands in `commit` during the run, never in `ref`.
	if job.Ref != "" {
		t.Fatalf("Trigger() ref = %q, want the empty default", job.Ref)
	}
	if job.CreatedAt == "" {
		t.Fatal("Trigger() did not set createdAt")
	}

	waitForBuildCondition(t, "job to finish", func() bool {
		current, err := manager.Job(ctx, job.ID)
		return err == nil && current != nil && current.Phase == contracts.BuildDone
	})

	current, err := manager.Job(ctx, job.ID)
	if err != nil {
		t.Fatalf("Job() error = %v", err)
	}
	if current.Commit != "abc123" || current.SourceRevision != "rev-1" || current.ImageRepository != "registry.example.test/mcp" {
		t.Fatalf("job metadata not recorded: %+v", current)
	}
	if current.Digest != "sha256:"+strings.Repeat("d", 64) || current.Manifest == nil || current.Manifest.Commit != "abc123" {
		t.Fatalf("build artifact provenance not recorded: %+v", current)
	}
	if !timestampTagPattern.MatchString(current.Tag) {
		t.Fatalf("job tag %q is not a timestamp tag", current.Tag)
	}
	if current.StartedAt == "" || current.FinishedAt == "" {
		t.Fatalf("job timestamps missing: %+v", current)
	}
	if current.Error != "" {
		t.Fatalf("job error = %q, want empty", current.Error)
	}

	inputs := executor.inputs()
	if len(inputs) != 1 {
		t.Fatalf("executor received %d builds, want 1", len(inputs))
	}
	input := inputs[0]
	if input.RepositoryURL != "https://example.test/repo.git" || input.Commit != "abc123" || input.Username != "bot" {
		t.Fatalf("execution input not derived from the repository: %+v", input)
	}
	if input.Authentication != string(contracts.RepositoryAuthHTTPSToken) || input.SecretRef != "env:GIT_TOKEN" {
		t.Fatalf("https-token secret not forwarded: %+v", input)
	}
	if input.Subdirectory != "services/mcp" || input.Context != "." || input.Dockerfile != "Dockerfile" {
		t.Fatalf("build paths not defaulted: %+v", input)
	}
	if input.Builder != "mcp-builder" {
		t.Fatalf("builder = %q, want mcp-builder", input.Builder)
	}
	wantTags := []string{current.Tag, "stable", "v1"}
	if !reflect.DeepEqual(input.Tags, wantTags) {
		t.Fatalf("tags = %v, want %v", input.Tags, wantTags)
	}
	if input.PushRetries != 2 || input.PushRetryDelayMs != 3000 {
		t.Fatalf("push retry defaults not forwarded: retries=%d delay=%d", input.PushRetries, input.PushRetryDelayMs)
	}

	// The log records the phase milestones and the executor output.
	lines, err := manager.ReadLog(ctx, job.ID, 50)
	if err != nil {
		t.Fatalf("ReadLog() error = %v", err)
	}
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"[build] mcp started", "[build] syncing repository repo", "[build] checkout /checkouts/repo", "[executor] building", "[build] pushed registry.example.test/mcp:" + current.Tag, "[build] digest " + current.Digest} {
		if !strings.Contains(joined, want) {
			t.Fatalf("job log does not contain %q:\n%s", want, joined)
		}
	}
}

func TestTriggerKeepsExplicitRef(t *testing.T) {
	ctx := context.Background()
	catalog := newFakeCatalog()
	catalog.entries["repo/mcp"] = &contracts.CatalogMcp{RepoID: "repo", ID: "mcp", Commit: "abc123", ImageRepository: "registry.example.test/mcp"}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{Spec: contracts.RepositorySpec{ID: "repo", URL: "https://example.test/repo.git", Ref: "main"}}
	manager := NewManager(ManagerOptions{
		Store:        newBuildStore(t),
		Catalog:      catalog,
		LogDirectory: t.TempDir(),
		Executor:     &fakeExecutor{},
	})
	job, err := manager.Trigger(ctx, "repo", "mcp", "release/1.0")
	if err != nil {
		t.Fatalf("Trigger() error = %v", err)
	}
	if job.Ref != "release/1.0" {
		t.Fatalf("Trigger() ref = %q, want the explicit ref", job.Ref)
	}
	// The build runs in a goroutine that writes a log file. Letting the test end
	// first races the temporary directory cleanup against that write, which shows
	// up as a flaky "TempDir RemoveAll cleanup: directory not empty".
	waitForBuildCondition(t, "the queued job to settle", func() bool {
		current, err := manager.Job(ctx, job.ID)
		return err == nil && current != nil &&
			(current.Phase == contracts.BuildFailed || current.Phase == contracts.BuildDone)
	})
	if catalog.resolvedRef != "release/1.0" || len(catalog.synced) != 0 {
		t.Fatalf("build resolved ref %q with default sync %v", catalog.resolvedRef, catalog.synced)
	}
}

func TestBuildRejectsStaleCatalogAfterSyncFailure(t *testing.T) {
	ctx := context.Background()
	catalog := newFakeCatalog()
	catalog.entries["repo/mcp"] = &contracts.CatalogMcp{RepoID: "repo", ID: "mcp", Commit: "old-commit", ImageRepository: "registry.test/mcp"}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{
		Spec:     contracts.RepositorySpec{ID: "repo", Ref: "main"},
		Checkout: &contracts.RepositoryCheckout{Commit: "old-commit", Error: "Git is offline"},
	}
	executor := &fakeExecutor{}
	manager := NewManager(ManagerOptions{Store: newBuildStore(t), Catalog: catalog, Executor: executor, LogDirectory: t.TempDir()})
	job, err := manager.Trigger(ctx, "repo", "mcp", "")
	if err != nil {
		t.Fatal(err)
	}
	waitForBuildCondition(t, "stale build rejection", func() bool {
		current, err := manager.Job(ctx, job.ID)
		return err == nil && current != nil && current.Phase == contracts.BuildFailed
	})
	if len(executor.inputs()) != 0 {
		t.Fatal("build used stale catalog after a failed refresh")
	}
}

func TestSshKeyRepositoryDoesNotForwardStoredSecretRef(t *testing.T) {
	ctx := context.Background()
	catalog := newFakeCatalog()
	catalog.entries["repo/mcp"] = &contracts.CatalogMcp{RepoID: "repo", ID: "mcp", Commit: "abc123", ImageRepository: "registry.example.test/mcp"}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{Spec: contracts.RepositorySpec{
		ID:        "repo",
		URL:       "git@example.test:repo.git",
		Auth:      contracts.RepositoryAuthSSHKey,
		SecretRef: "env:SHOULD_NOT_BE_FORWARDED",
	}}
	executor := &fakeExecutor{}
	manager := NewManager(ManagerOptions{
		Store:        newBuildStore(t),
		Catalog:      catalog,
		LogDirectory: t.TempDir(),
		Executor:     executor,
	})
	job, err := manager.Trigger(ctx, "repo", "mcp", "main")
	if err != nil {
		t.Fatalf("Trigger() error = %v", err)
	}
	waitForBuildCondition(t, "job to finish", func() bool {
		current, err := manager.Job(ctx, job.ID)
		return err == nil && current != nil && current.Phase == contracts.BuildDone
	})
	inputs := executor.inputs()
	if len(inputs) != 1 {
		t.Fatalf("executor received %d builds, want 1", len(inputs))
	}
	if inputs[0].Authentication != string(contracts.RepositoryAuthSSHKey) {
		t.Fatalf("authentication = %q, want ssh-key", inputs[0].Authentication)
	}
	if inputs[0].SecretRef != "" {
		t.Fatalf("ssh-key repository forwarded its stored secretRef %q", inputs[0].SecretRef)
	}
}

func TestTriggerFailsWhenMcpIsUnknown(t *testing.T) {
	ctx := context.Background()
	manager := NewManager(ManagerOptions{
		Store:        newBuildStore(t),
		Catalog:      newFakeCatalog(),
		LogDirectory: t.TempDir(),
		Executor:     &fakeExecutor{},
	})
	job, err := manager.Trigger(ctx, "repo", "missing", "main")
	if err != nil {
		t.Fatalf("Trigger() error = %v", err)
	}
	waitForBuildCondition(t, "job to fail", func() bool {
		current, err := manager.Job(ctx, job.ID)
		return err == nil && current != nil && current.Phase == contracts.BuildFailed
	})
	current, err := manager.Job(ctx, job.ID)
	if err != nil {
		t.Fatalf("Job() error = %v", err)
	}
	if !strings.Contains(current.Error, "was not found in repository") {
		t.Fatalf("job error = %q, want a not-found message", current.Error)
	}
	if current.FinishedAt == "" {
		t.Fatal("failed job has no finishedAt")
	}
}

func TestReadLogSlice(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	manager := NewManager(ManagerOptions{
		Store:        newBuildStore(t),
		Catalog:      newFakeCatalog(),
		LogDirectory: directory,
	})
	if err := os.WriteFile(filepath.Join(directory, "job-1.log"), []byte("one\n\n two \r\nthree\r\n"), 0o600); err != nil {
		t.Fatalf("write log: %v", err)
	}

	cases := []struct {
		name   string
		count  int
		mode   string
		offset int
		want   []string
	}{
		{"tail keeps the last lines", 2, "tail", 0, []string{" two ", "three"}},
		{"tail of zero keeps one line", 0, "tail", 0, []string{"three"}},
		{"tail of everything", 10, "tail", 0, []string{"one", " two ", "three"}},
		{"offset window", 1, "offset", 1, []string{" two "}},
		{"offset to the end", 5, "offset", 2, []string{"three"}},
		{"offset past the end", 5, "offset", 10, []string{}},
		{"offset with zero count", 0, "offset", 0, []string{}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			slice, err := manager.ReadLogSlice(ctx, "job-1", testCase.count, testCase.mode, testCase.offset)
			if err != nil {
				t.Fatalf("ReadLogSlice() error = %v", err)
			}
			if slice.Total != 3 {
				t.Fatalf("total = %d, want 3", slice.Total)
			}
			if len(slice.Lines) != len(testCase.want) {
				t.Fatalf("lines = %v, want %v", slice.Lines, testCase.want)
			}
			for index, want := range testCase.want {
				if slice.Lines[index] != want {
					t.Fatalf("lines = %v, want %v", slice.Lines, testCase.want)
				}
			}
		})
	}

	lines, err := manager.ReadLog(ctx, "job-1", 2)
	if err != nil {
		t.Fatalf("ReadLog() error = %v", err)
	}
	if !reflect.DeepEqual(lines, []string{" two ", "three"}) {
		t.Fatalf("ReadLog() = %v, want the last two lines", lines)
	}

	missing, err := manager.ReadLogSlice(ctx, "missing", 5, "tail", 0)
	if err != nil {
		t.Fatalf("ReadLogSlice() on a missing file error = %v", err)
	}
	if len(missing.Lines) != 0 || missing.Total != 0 {
		t.Fatalf("missing log = %+v, want an empty page with total 0", missing)
	}
	missingLines, err := manager.ReadLog(ctx, "missing", 5)
	if err != nil {
		t.Fatalf("ReadLog() on a missing file error = %v", err)
	}
	if len(missingLines) != 0 {
		t.Fatalf("missing log lines = %v, want none", missingLines)
	}
}

func TestPrepareRecovery(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "builds.json")
	document := CreateDefaultBuilds()
	document.Jobs["building"] = contracts.BuildJob{ID: "building", RepoID: "repo", McpID: "mcp", Phase: contracts.BuildBuilding, CreatedAt: "2025-01-01T00:00:00.000Z", StartedAt: "2025-01-01T00:00:01.000Z"}
	document.Jobs["done"] = contracts.BuildJob{ID: "done", RepoID: "repo", McpID: "mcp", Phase: contracts.BuildDone, CreatedAt: "2025-01-01T00:00:00.000Z", FinishedAt: "2025-01-01T00:00:02.000Z"}
	document.Jobs["queued"] = contracts.BuildJob{ID: "queued", RepoID: "repo", McpID: "mcp", Phase: contracts.BuildQueued, CreatedAt: "2025-01-01T00:00:00.000Z"}
	data, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("marshal document: %v", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write document: %v", err)
	}

	catalog := newFakeCatalog()
	catalog.entries["repo/mcp"] = &contracts.CatalogMcp{RepoID: "repo", ID: "mcp", Commit: "abc123", ImageRepository: "registry.example.test/mcp"}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{Spec: contracts.RepositorySpec{ID: "repo", URL: "https://example.test/repo.git", Ref: "main"}}
	manager := NewManager(ManagerOptions{
		Store:        database.NewFileDocStore(path, CreateDefaultBuilds, NormalizeBuildsDocument),
		Catalog:      catalog,
		LogDirectory: filepath.Join(t.TempDir(), "logs"),
		Executor:     &fakeExecutor{},
	})

	if err := manager.PrepareRecovery(ctx); err != nil {
		t.Fatalf("PrepareRecovery() error = %v", err)
	}

	interrupted, err := manager.Job(ctx, "building")
	if err != nil {
		t.Fatalf("Job() error = %v", err)
	}
	if interrupted.Phase != contracts.BuildFailed {
		t.Fatalf("interrupted phase = %q, want failed", interrupted.Phase)
	}
	if interrupted.Error != BuildInterruptedMessage {
		t.Fatalf("interrupted error = %q, want the interrupted message", interrupted.Error)
	}
	if interrupted.FinishedAt == "" {
		t.Fatal("interrupted job has no finishedAt")
	}
	logLines, err := manager.ReadLog(ctx, "building", 50)
	if err != nil {
		t.Fatalf("ReadLog() error = %v", err)
	}
	if !strings.Contains(strings.Join(logLines, "\n"), BuildInterruptedMessage) {
		t.Fatalf("interrupted job log does not record the message: %v", logLines)
	}

	untouched, err := manager.Job(ctx, "done")
	if err != nil {
		t.Fatalf("Job() error = %v", err)
	}
	if untouched.Phase != contracts.BuildDone || untouched.Error != "" || untouched.FinishedAt != "2025-01-01T00:00:02.000Z" {
		t.Fatalf("terminal job was modified: %+v", untouched)
	}

	waitForBuildCondition(t, "re-queued job to finish", func() bool {
		current, err := manager.Job(ctx, "queued")
		return err == nil && current != nil && current.Phase == contracts.BuildDone
	})
}

func TestRetryStartsAFreshJob(t *testing.T) {
	ctx := context.Background()
	catalog := newFakeCatalog()
	catalog.entries["repo/mcp"] = &contracts.CatalogMcp{RepoID: "repo", ID: "mcp", Commit: "abc123", ImageRepository: "registry.example.test/mcp"}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{Spec: contracts.RepositorySpec{ID: "repo", URL: "https://example.test/repo.git", Ref: "main"}}
	store := newBuildStore(t)
	if _, err := store.Load(ctx); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if _, err := store.Mutate(ctx, func(document *BuildsDocument) error {
		document.Jobs["failed"] = contracts.BuildJob{ID: "failed", RepoID: "repo", McpID: "mcp", Ref: "reviewed-commit", Phase: contracts.BuildFailed, CreatedAt: "2025-01-01T00:00:00.000Z"}
		document.Jobs["done"] = contracts.BuildJob{ID: "done", RepoID: "repo", McpID: "mcp", Phase: contracts.BuildDone, CreatedAt: "2025-01-01T00:00:00.000Z"}
		return nil
	}); err != nil {
		t.Fatalf("Mutate() error = %v", err)
	}
	manager := NewManager(ManagerOptions{Store: store, Catalog: catalog, LogDirectory: t.TempDir(), Executor: &fakeExecutor{}})
	// Retry starts a background build. Drain it before TempDir cleanup, even
	// when an assertion fails, so log/state writes cannot race directory removal.
	t.Cleanup(func() {
		waitForBuildCondition(t, "retry worker to exit", manager.queue.Idle)
	})

	retried, err := manager.Retry(ctx, "failed")
	if err != nil {
		t.Fatalf("Retry() error = %v", err)
	}
	if retried == nil || retried.ID == "failed" || retried.Phase != contracts.BuildQueued {
		t.Fatalf("Retry() = %+v, want a fresh queued job", retried)
	}
	if retried.RepoID != "repo" || retried.McpID != "mcp" || retried.Ref != "reviewed-commit" {
		t.Fatalf("Retry() did not copy the target: %+v", retried)
	}

	notRetryable, err := manager.Retry(ctx, "done")
	if err != nil {
		t.Fatalf("Retry() error = %v", err)
	}
	if notRetryable != nil {
		t.Fatalf("Retry() on a done job = %+v, want nil", notRetryable)
	}
	unknown, err := manager.Retry(ctx, "nope")
	if err != nil {
		t.Fatalf("Retry() error = %v", err)
	}
	if unknown != nil {
		t.Fatalf("Retry() on an unknown job = %+v, want nil", unknown)
	}
	waitForBuildCondition(t, "retried job to finish", func() bool {
		current, err := manager.Job(ctx, retried.ID)
		return err == nil && current != nil && current.Phase == contracts.BuildDone
	})
}

func TestListReturnsNewestFirst(t *testing.T) {
	ctx := context.Background()
	store := newBuildStore(t)
	if _, err := store.Load(ctx); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if _, err := store.Mutate(ctx, func(document *BuildsDocument) error {
		document.Jobs["older"] = contracts.BuildJob{ID: "older", Phase: contracts.BuildDone, CreatedAt: "2025-01-01T00:00:00.000Z"}
		document.Jobs["newer"] = contracts.BuildJob{ID: "newer", Phase: contracts.BuildDone, CreatedAt: "2025-02-01T00:00:00.000Z"}
		return nil
	}); err != nil {
		t.Fatalf("Mutate() error = %v", err)
	}
	manager := NewManager(ManagerOptions{Store: store, Catalog: newFakeCatalog(), LogDirectory: t.TempDir()})
	jobs, err := manager.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(jobs) != 2 || jobs[0].ID != "newer" || jobs[1].ID != "older" {
		t.Fatalf("List() = %+v, want newer first", jobs)
	}
}

func TestNormalizeBuildsDocument(t *testing.T) {
	normalized := NormalizeBuildsDocument(BuildsDocument{})
	if normalized.Version != 1 {
		t.Fatalf("version = %d, want 1", normalized.Version)
	}
	if normalized.Jobs == nil {
		t.Fatal("jobs map is nil, want an empty map")
	}
	normalized = NormalizeBuildsDocument(BuildsDocument{Version: 7, Jobs: map[string]contracts.BuildJob{"a": {ID: "a"}}})
	if normalized.Version != 1 || len(normalized.Jobs) != 1 {
		t.Fatalf("normalized = %+v, want version 1 with the existing jobs", normalized)
	}
}

// TestBuildSyncsTheRepositoryBeforeResolving pins the missing sync: the job log
// said "syncing repository" while the entry was read from the last scan, so a
// build could compile a stale commit — or fail with "MCP not found" for a
// repository that had simply never been cloned.
func TestBuildSyncsTheRepositoryBeforeResolving(t *testing.T) {
	ctx := context.Background()
	catalog := newFakeCatalog()
	catalog.entries["repo/weather"] = &contracts.CatalogMcp{
		RepoID: "repo", ID: "weather", ImageRepository: "registry.local/weather", Commit: "abc123",
	}
	catalog.repositories["repo"] = &contracts.CatalogEntryView{
		Spec: contracts.RepositorySpec{ID: "repo", URL: "https://git.local/repo.git"},
	}
	manager := NewManager(ManagerOptions{
		Store:        newBuildStore(t),
		Catalog:      catalog,
		LogDirectory: filepath.Join(t.TempDir(), "build-logs"),
		Executor:     &fakeExecutor{result: ExecutionResult{Digest: "sha256:" + strings.Repeat("a", 64)}},
	})

	job, err := manager.Trigger(ctx, "repo", "weather", "")
	if err != nil {
		t.Fatalf("Trigger: %v", err)
	}
	waitForBuildCondition(t, "the build to finish", func() bool {
		current, err := manager.Job(ctx, job.ID)
		return err == nil && current != nil && current.Phase == contracts.BuildDone
	})

	if len(catalog.synced) != 1 || catalog.synced[0] != "repo" {
		t.Fatalf("synced = %v, want the built repository", catalog.synced)
	}
}
