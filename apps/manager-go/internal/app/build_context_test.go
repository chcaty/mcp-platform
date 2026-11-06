package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/build/buildkit"
	sourcecatalog "github.com/mcp-platform/manager/internal/source/catalog"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

type committedSourceExecutor struct {
	t         *testing.T
	want      string
	mutate    func()
	directory string
}

func (e *committedSourceExecutor) Status(context.Context) (buildkit.Status, error) {
	return buildkit.Status{Available: true}, nil
}

func (e *committedSourceExecutor) Build(_ context.Context, input buildkit.Input) (buildkit.Result, error) {
	e.directory = input.ContextDir
	if e.mutate != nil {
		e.mutate()
	}
	contents, err := os.ReadFile(filepath.Join(input.ContextDir, "source.txt"))
	if err != nil || string(contents) != e.want {
		e.t.Fatalf("built source = %q, error = %v, want %q", contents, err, e.want)
	}
	return buildkit.Result{Digest: "sha256:committed"}, nil
}

func buildSourceFixture(t *testing.T) (*sourcecatalog.Service, string, string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("MCP_TEST_BUILD_CREDENTIAL", "build-fixture-token")
	document := sourcecatalog.DefaultDocument()
	for _, id := range []string{"a-main", "b-release"} {
		directory := filepath.Join(root, id)
		if err := os.MkdirAll(filepath.Join(directory, "service", "context"), 0o755); err != nil {
			t.Fatal(err)
		}
		gitForBuildTest(t, "init", directory)
		gitForBuildTest(t, "-C", directory, "config", "user.email", "build@example.test")
		gitForBuildTest(t, "-C", directory, "config", "user.name", "Build test")
		if err := os.WriteFile(filepath.Join(directory, "service", "context", "source.txt"), []byte(id), 0o644); err != nil {
			t.Fatal(err)
		}
		gitForBuildTest(t, "-C", directory, "add", ".")
		gitForBuildTest(t, "-C", directory, "commit", "-m", id)
		commit := gitForBuildTest(t, "-C", directory, "rev-parse", "HEAD")
		spec := contracts.RepositorySpec{ID: id, URL: "https://example.test/shared.git", Ref: id, Enabled: true}
		spec.Auth, spec.SecretRef = contracts.RepositoryAuthHTTPSToken, "env:MCP_TEST_BUILD_CREDENTIAL"
		gitForBuildTest(t, "-C", directory, "remote", "add", "origin", spec.URL)
		document.Repositories[id] = spec
		document.Checkouts[id] = sourcecatalog.Entry{Spec: spec, Checkout: &contracts.RepositoryCheckout{Commit: commit}}
	}
	store := docstore.NewFile(filepath.Join(t.TempDir(), "catalog.json"),
		func() sourcecatalog.Document { return document }, sourcecatalog.NormalizeDocument)
	service := sourcecatalog.New(sourcecatalog.Options{Root: root, Store: store})
	return service, root, document.Checkouts["b-release"].Checkout.Commit
}

func gitForBuildTest(t *testing.T, args ...string) string {
	t.Helper()
	output, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func TestBuildAdapterPinsExactRepositoryAndCommitAcrossCheckoutMutation(t *testing.T) {
	service, root, commit := buildSourceFixture(t)
	checkout := filepath.Join(root, "b-release")
	// The catalog may already be on a newer commit when this queued build runs.
	if err := os.WriteFile(filepath.Join(checkout, "service", "context", "source.txt"), []byte("newer commit"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitForBuildTest(t, "-C", checkout, "commit", "-am", "newer commit")
	executor := &committedSourceExecutor{t: t, want: "b-release", mutate: func() {
		// A catalog removal during Docker execution must not remove its source.
		if err := os.RemoveAll(checkout); err != nil {
			t.Fatal(err)
		}
	}}
	adapter := buildExecutorAdapter{executor: executor, catalog: service}
	result, err := adapter.Build(context.Background(), build.ExecutionInput{
		RepositoryID: "b-release", RepositoryURL: "https://example.test/shared.git", Commit: commit,
		Subdirectory: "service", Context: "context", ImageRepository: "release-image",
	}, nil)
	if err != nil || result.Digest == "" {
		t.Fatalf("Build result = %+v, error = %v", result, err)
	}
	if _, err := os.Stat(executor.directory); !os.IsNotExist(err) {
		t.Fatalf("snapshot remained after build: %v", err)
	}
}

func TestRuntimeControlBuildUsesCommitToResolveLegacyDuplicateURL(t *testing.T) {
	service, _, commit := buildSourceFixture(t)
	executor := &committedSourceExecutor{t: t, want: "b-release"}
	adapter := runtimeControlBuildExecutor{buildExecutorAdapter{executor: executor, catalog: service}}
	_, err := adapter.Build(context.Background(), map[string]any{
		"repositoryUrl": "https://example.test/shared.git", "commit": commit,
		"subdirectory": "service", "context": "context", "imageRepository": "release-image",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(executor.directory); !os.IsNotExist(err) {
		t.Fatal("runtime-control build snapshot was not cleaned up")
	}
}

func TestRepositoryBuildContextFailsClosed(t *testing.T) {
	service, _, commit := buildSourceFixture(t)
	for _, testCase := range []struct {
		name    string
		id      string
		url     string
		commit  string
		context string
	}{
		{name: "missing repository", id: "missing", commit: commit, context: "."},
		{name: "suffix must not alias existing commit", id: "b-release", commit: commit + "abcd", context: "."},
		{name: "URL mismatch", id: "b-release", url: "https://other.test/repo.git", commit: commit, context: "."},
		{name: "missing commit object", id: "b-release", commit: strings.Repeat("a", 40), context: "."},
		{name: "unresolved commit", id: "b-release", commit: "release", context: "."},
		{name: "escape checkout", id: "b-release", commit: commit, context: "../../other"},
		{name: "absolute host context", id: "b-release", commit: commit, context: t.TempDir()},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			path, cleanup, err := prepareBuildContext(context.Background(), service, testCase.id, testCase.url, testCase.commit, "", testCase.context)
			defer cleanup()
			if err == nil || path != "" {
				t.Fatalf("context = %q error = %v", path, err)
			}
		})
	}
}

func TestBuildSnapshotRefusesChangedOriginBeforeHydratingBlobs(t *testing.T) {
	service, root, commit := buildSourceFixture(t)
	var requests, credentials atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if _, password, ok := r.BasicAuth(); ok && password == "build-fixture-token" {
			credentials.Add(1)
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	dir := filepath.Join(root, "b-release")
	gitForBuildTest(t, "-C", dir, "remote", "set-url", "origin", server.URL)
	blob := gitForBuildTest(t, "-C", dir, "rev-parse", "HEAD:service/context/source.txt")
	if err := os.Remove(filepath.Join(dir, ".git", "objects", blob[:2], blob[2:])); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "mcp-partial"), []byte("blob:none\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, cleanup, err := prepareBuildContext(t.Context(), service, "b-release", "", commit, "service", "context")
	defer cleanup()
	if err == nil || requests.Load() != 0 {
		t.Fatalf("changed origin received %d requests (%d with repository credentials), error = %v", requests.Load(), credentials.Load(), err)
	}
}

func TestBuildSnapshotRechecksRepositoryRegistration(t *testing.T) {
	service, _, commit := buildSourceFixture(t)
	view, err := service.Get(t.Context(), "b-release")
	if err != nil {
		t.Fatal(err)
	}
	hash := plumbing.NewHash(commit)
	// A catalog view may have been selected before a replacement or disable.
	if err := service.ExportBuildContext(t.Context(), view.Spec.ID, "https://example.test/previous.git", hash, t.TempDir(), nil); err == nil {
		t.Fatal("exported source for a previous repository URL")
	}
	view.Spec.Enabled = false
	if _, err := service.Put(t.Context(), view.Spec); err != nil {
		t.Fatal(err)
	}
	if err := service.ExportBuildContext(t.Context(), view.Spec.ID, view.Spec.URL, hash, t.TempDir(), nil); err == nil {
		t.Fatal("catalog exported a disabled repository after lookup")
	}
	_, cleanup, err := prepareBuildContext(t.Context(), service, "b-release", "", commit, "service", "context")
	defer cleanup()
	if err == nil {
		t.Fatal("exported source from a disabled repository")
	}
}

func TestBuildSnapshotResolvesCommittedContextSymlinks(t *testing.T) {
	service, root, _ := buildSourceFixture(t)
	dir := filepath.Join(root, "b-release")
	if err := os.Mkdir(filepath.Join(dir, "shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shared", "value"), []byte("committed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../shared", filepath.Join(dir, "service", "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "service", "outside")); err != nil {
		t.Fatal(err)
	}
	gitForBuildTest(t, "-C", dir, "add", ".")
	gitForBuildTest(t, "-C", dir, "commit", "-m", "linked contexts")
	commit := gitForBuildTest(t, "-C", dir, "rev-parse", "HEAD")
	path, cleanup, err := prepareBuildContext(t.Context(), service, "b-release", "", commit, "service", "linked")
	defer cleanup()
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(path, "value")); err != nil || string(data) != "committed" {
		t.Fatalf("linked context = %q, err = %v", data, err)
	}
	_, cleanup, err = prepareBuildContext(t.Context(), service, "b-release", "", commit, "service", "outside")
	defer cleanup()
	if err == nil {
		t.Fatal("accepted context symlink outside the exported tree")
	}
}
