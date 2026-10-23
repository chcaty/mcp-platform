package build

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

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
