package app

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/buildkitexec"
	sourcecatalog "github.com/mcp-platform/manager/internal/source/catalog"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

type committedSourceExecutor struct {
	t         *testing.T
	want      string
	mutate    func()
	directory string
}

func (e *committedSourceExecutor) Status(context.Context) (buildkitexec.Status, error) {
	return buildkitexec.Status{Available: true}, nil
}

func (e *committedSourceExecutor) Build(_ context.Context, input buildkitexec.Input) (buildkitexec.Result, error) {
	e.directory = input.ContextDir
	if e.mutate != nil {
		e.mutate()
	}
	contents, err := os.ReadFile(filepath.Join(input.ContextDir, "source.txt"))
	if err != nil || string(contents) != e.want {
		e.t.Fatalf("built source = %q, error = %v, want %q", contents, err, e.want)
	}
	return buildkitexec.Result{Digest: "sha256:committed"}, nil
}

func buildSourceFixture(t *testing.T) (*sourcecatalog.Service, string, string) {
	t.Helper()
	root := t.TempDir()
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
	adapter := buildExecutorAdapter{executor: executor, catalog: service, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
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
	adapter := runtimeControlBuildExecutor{executor: executor, catalog: service}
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
