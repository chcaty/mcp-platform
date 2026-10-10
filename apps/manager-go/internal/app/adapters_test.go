package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/runtime"
)

type executorFixture struct {
	status runtime.BuildkitStatus
	err    error
	input  runtime.BuildExecutionInput
	ctx    context.Context
}

func (f *executorFixture) Status(ctx context.Context) (runtime.BuildkitStatus, error) {
	f.ctx = ctx
	return f.status, f.err
}
func (f *executorFixture) Build(ctx context.Context, input runtime.BuildExecutionInput) (runtime.BuildExecutionResult, error) {
	f.ctx, f.input = ctx, input
	if input.OnLog != nil {
		input.OnLog("building")
	}
	return runtime.BuildExecutionResult{Digest: "sha256:test"}, f.err
}

func TestBuildAdapterProbe(t *testing.T) {
	failure := errors.New("probe failed")
	for _, tc := range []struct {
		name      string
		available bool
		err       error
		want      string
	}{
		{name: "available", available: true, want: build.BuildkitOK},
		{name: "unavailable", want: build.BuildkitError},
		{name: "probe error", err: failure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			executor := &executorFixture{status: runtime.BuildkitStatus{Available: tc.available, Builder: "builder", Detail: "detail", Error: "unavailable"}, err: tc.err}
			got, err := (buildExecutorAdapter{executor: executor}).Probe(ctx)
			if !errors.Is(err, tc.err) {
				t.Fatalf("Probe error = %v, want %v", err, tc.err)
			}
			if tc.err == nil && (got.Status != tc.want || got.Builder != "builder") {
				t.Fatalf("Probe = %+v", got)
			}
			if executor.ctx != ctx {
				t.Fatal("Probe lost context")
			}
		})
	}
}

func TestBuildAdapterExecution(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	executor := &executorFixture{}
	adapter := buildExecutorAdapter{executor: executor, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	input := build.ExecutionInput{Context: t.TempDir(), Dockerfile: "Dockerfile", ImageRepository: "registry/mcp", Tags: []string{"latest"}, BuildArgs: map[string]string{"MODE": "test"}}
	var logs []string
	result, err := adapter.Build(ctx, input, func(line string) { logs = append(logs, line) })
	if err != nil {
		t.Fatal(err)
	}
	wantInput := runtime.BuildExecutionInput{
		ContextDir: input.Context,
		Dockerfile: input.Dockerfile,
		Image:      input.ImageRepository,
		Tags:       input.Tags,
		BuildArgs:  input.BuildArgs,
	}
	gotInput := executor.input
	gotInput.OnLog = nil // Callback behavior is asserted through the emitted logs.
	if !reflect.DeepEqual(gotInput, wantInput) {
		t.Fatalf("build input = %+v, want %+v", gotInput, wantInput)
	}
	if result.Digest != "sha256:test" {
		t.Fatalf("digest = %q", result.Digest)
	}
	if executor.ctx != ctx {
		t.Fatal("Build lost the caller context")
	}
	if !reflect.DeepEqual(logs, []string{"building"}) {
		t.Fatalf("build logs = %v", logs)
	}
	executor.err = errors.New("build failed")
	if _, err := adapter.Build(ctx, input, nil); !errors.Is(err, executor.err) {
		t.Fatalf("Build error = %v", err)
	}
}

func TestBuildContextWithoutCatalog(t *testing.T) {
	for _, value := range []string{"", "relative/context", t.TempDir()} {
		t.Run(value, func(t *testing.T) {
			want := value
			if want == "" {
				want = "."
			}
			want = filepath.FromSlash(want)
			got, _, err := prepareBuildContext(context.Background(), nil, "", "", "", "", value)
			if !filepath.IsAbs(want) {
				if err == nil || got != "" {
					t.Fatalf("unidentified relative context = %q, error = %v", got, err)
				}
				return
			}
			if err != nil || got != want {
				t.Fatalf("context = %q, want %q", got, want)
			}
		})
	}
}
