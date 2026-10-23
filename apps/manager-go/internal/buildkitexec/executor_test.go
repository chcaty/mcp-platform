package buildkitexec

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	bkclient "github.com/moby/buildkit/client"
	"github.com/moby/buildkit/exporter/containerimage/exptypes"
)

// TestDockerfileName pins the path the dockerfile frontend is handed. It replaces
// the buildx-era assumption that the Dockerfile was simply a CLI argument: the
// frontend can only read inside its local mounts, so a Dockerfile outside the
// context must be rejected here rather than deep inside buildkitd.
func TestDockerfileName(t *testing.T) {
	contextDir := t.TempDir()
	cases := []struct {
		name      string
		requested string
		want      string
		wantError bool
	}{
		{name: "empty request is the default name", requested: "", want: "Dockerfile"},
		{name: "relative path stays context relative", requested: "docker/Dockerfile.dev", want: "docker/Dockerfile.dev"},
		{
			name:      "absolute path inside the context becomes context relative",
			requested: filepath.Join(contextDir, "docker", "Dockerfile"),
			want:      "docker/Dockerfile",
		},
		{
			name:      "absolute path outside the context is rejected",
			requested: filepath.Join(filepath.Dir(contextDir), "outside.Dockerfile"),
			wantError: true,
		},
		{name: "a parent escape is rejected", requested: "../outside.Dockerfile", wantError: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := dockerfileName(contextDir, testCase.requested)
			if testCase.wantError {
				if err == nil {
					t.Fatalf("dockerfileName(%q, %q) = %q, want an error", contextDir, testCase.requested, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("dockerfileName(%q, %q) error = %v", contextDir, testCase.requested, err)
			}
			if got != testCase.want {
				t.Fatalf("dockerfileName(%q, %q) = %q, want %q", contextDir, testCase.requested, got, testCase.want)
			}
		})
	}
}

func TestDockerfileNameRejectsSymlinkOutsideContext(t *testing.T) {
	parent := t.TempDir()
	contextDir := filepath.Join(parent, "context")
	if err := os.Mkdir(contextDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "outside.Dockerfile")
	if err := os.WriteFile(outside, []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(contextDir, "Dockerfile")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if name, err := dockerfileName(contextDir, ""); err == nil {
		t.Fatalf("outside Dockerfile was accepted as %q", name)
	}
}

// TestBuildTags covers the image repository/tag expansion. buildTags survived the
// buildx removal unchanged; the covering test moved here from
// runtime_helpers_test.go with the blank-tag case the old one missed.
func TestBuildTags(t *testing.T) {
	cases := []struct {
		image string
		tags  []string
		want  []string
	}{
		{image: "registry/mcp", tags: nil, want: []string{"registry/mcp"}},
		{image: "registry/mcp", tags: []string{"1", "latest"}, want: []string{"registry/mcp:1", "registry/mcp:latest"}},
		{image: "", tags: []string{"solo"}, want: []string{"solo"}},
		{image: "", tags: nil, want: nil},
		// 空白 tag 只是 JSON 里的噪声，不该变成 "registry/mcp:" 这样的空引用。
		{image: "registry/mcp", tags: []string{"1", " ", ""}, want: []string{"registry/mcp:1"}},
		{image: " registry/mcp ", tags: []string{" latest "}, want: []string{"registry/mcp:latest"}},
		{image: "", tags: []string{"  "}, want: nil},
	}
	for _, testCase := range cases {
		got := buildTags(testCase.image, testCase.tags)
		if !slices.Equal(got, testCase.want) {
			t.Fatalf("buildTags(%q, %#v) = %#v, want %#v", testCase.image, testCase.tags, got, testCase.want)
		}
	}
}

// TestBuildkitDetail pins the status line the Console shows. It replaces
// TestBuildkitNodeStatuses: reachability is no longer parsed out of
// `buildx inspect` text (which could print `Status: inactive` while exiting 0),
// it is proven by a gateway Info round trip. The unavailable case is covered by
// TestStatusReportsAnUnconnectableEndpoint; the detail construction — the only
// text left — is covered here.
func TestBuildkitDetail(t *testing.T) {
	t.Run("nil info still reports a running endpoint", func(t *testing.T) {
		detail := buildkitDetail("tcp://buildkitd:1234", nil)
		if !strings.Contains(detail, "endpoint: tcp://buildkitd:1234") {
			t.Fatalf("detail = %q, want the endpoint", detail)
		}
		if !strings.Contains(detail, "status: running") {
			t.Fatalf("detail = %q, want status: running", detail)
		}
	})

	t.Run("versions are reported", func(t *testing.T) {
		detail := buildkitDetail("tcp://buildkitd:1234", &bkclient.Info{BuildkitVersion: bkclient.BuildkitVersion{
			Version:           "v0.34.0",
			DockerfileVersion: "1.19.0",
		}})
		if !strings.Contains(detail, "buildkit: v0.34.0") {
			t.Fatalf("detail = %q, want the buildkit version", detail)
		}
		if !strings.Contains(detail, "dockerfile: 1.19.0") {
			t.Fatalf("detail = %q, want the dockerfile version", detail)
		}
	})

	t.Run("package is the fallback when the version is empty", func(t *testing.T) {
		detail := buildkitDetail("tcp://buildkitd:1234", &bkclient.Info{BuildkitVersion: bkclient.BuildkitVersion{
			Package: "github.com/moby/buildkit",
		}})
		if !strings.Contains(detail, "buildkit: github.com/moby/buildkit") {
			t.Fatalf("detail = %q, want the package name", detail)
		}
	})
}

// TestBuildkitExecutorBuilderNameAndEndpoint pins what is left of the builder
// identity: with the gateway protocol there is no builder object, only the
// Console label and the endpoint string in logs and errors.
func TestBuildkitExecutorBuilderNameAndEndpoint(t *testing.T) {
	executor, ok := New(Options{}).(*buildkitExecutor)
	if !ok {
		t.Fatal("New did not return a buildkit executor")
	}
	if got := executor.builderName(); got != "default" {
		t.Fatalf("builderName() = %q, want %q", got, "default")
	}
	if got := executor.endpoint(); !strings.Contains(got, "embedded") {
		t.Fatalf("endpoint() = %q, want the embedded BuildKit", got)
	}

	custom, ok := New(Options{Builder: "mcp-builder", Address: "tcp://buildkitd:1234"}).(*buildkitExecutor)
	if !ok {
		t.Fatal("New did not return a buildkit executor")
	}
	if got := custom.builderName(); got != "mcp-builder" {
		t.Fatalf("builderName() = %q, want %q", got, "mcp-builder")
	}
	if got := custom.endpoint(); got != "tcp://buildkitd:1234" {
		t.Fatalf("endpoint() = %q, want the configured address", got)
	}
}

// TestStatusReportsAnUnconnectableEndpoint replaces TestStatusReportsAnUnreachableDaemon:
// the old test fed an `inactive` node line to a text parser. The gateway client
// has no such text — an unusable builder is one whose client cannot even be
// constructed — so this pins the same contract (Status itself succeeds, the
// builder is reported unavailable, and the error is actionable) against a
// malformed address, which fails before any dial. The available branch needs a
// real buildkitd Info round trip and is deliberately not exercised here.
func TestStatusReportsAnUnconnectableEndpoint(t *testing.T) {
	executor, ok := New(Options{Address: "://not-a-dialable-address"}).(*buildkitExecutor)
	if !ok {
		t.Fatal("New did not return a buildkit executor")
	}
	status, err := executor.Status(context.Background())
	if err != nil {
		t.Fatalf("Status() error = %v, want nil (unavailability is reported in the status)", err)
	}
	if status.Available || status.Error == "" {
		t.Fatalf("status = %+v, want unavailable with an error", status)
	}
	if status.Builder != "default" {
		t.Fatalf("status.Builder = %q, want the display label", status.Builder)
	}
}

// TestExecutorRejectsInvalidBuildInput covers the pure validation paths:
// they all return before connect(), so no buildkitd is involved. Anything past
// them would need a live gateway.
func TestExecutorRejectsInvalidBuildInput(t *testing.T) {
	executor := New(Options{})
	contextDir := t.TempDir()

	notADirectory := filepath.Join(contextDir, "mcp.yaml")
	if err := os.WriteFile(notADirectory, []byte("image: x\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	outside := filepath.Join(filepath.Dir(contextDir), "outside.Dockerfile")

	cases := []struct {
		name    string
		input   Input
		wantSub string
	}{
		{
			name:    "no image and no tags",
			input:   Input{ContextDir: contextDir},
			wantSub: "build image is required",
		},
		{
			name:    "context is not a directory",
			input:   Input{Image: "registry.local/mcp:1", ContextDir: notADirectory},
			wantSub: "is not a directory",
		},
		{
			name:    "dockerfile outside the context",
			input:   Input{Image: "registry.local/mcp:1", ContextDir: contextDir, Dockerfile: outside},
			wantSub: "outside the build context",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := executor.Build(context.Background(), testCase.input); err == nil {
				t.Fatalf("Build(%+v) = nil error, want %q", testCase.input, testCase.wantSub)
			} else if !strings.Contains(err.Error(), testCase.wantSub) {
				t.Fatalf("Build(%+v) error = %v, want %q", testCase.input, err, testCase.wantSub)
			}
		})
	}
}

// TestSolveOptionsPinsTheFrontendAndExporterContract checks every string a solve
// sends to buildkitd.
//
// None of these is checked by a compiler and none of them fails in a unit test:
// a wrong local mount name makes the frontend report `no access allowed to dir`,
// a wrong attribute key makes the exporter push an untagged image, and a missing
// `push` silently leaves the image out of the registry. They are asserted here
// because they can only be caught against a live buildkitd otherwise.
func TestSolveOptionsPinsTheFrontendAndExporterContract(t *testing.T) {
	contextDir := t.TempDir()
	options, err := solveOptions(Input{
		Image:      "registry.example.com/mcp/demo",
		Tags:       []string{"20260101000000", "latest"},
		Dockerfile: "build/Dockerfile",
		BuildArgs:  map[string]string{"VERSION": "1.2.3", "DEBUG": ""},
	}, contextDir, contextDir, "build/Dockerfile")
	if err != nil {
		t.Fatalf("solveOptions: %v", err)
	}

	if options.Frontend != "dockerfile.v0" {
		t.Fatalf("frontend = %q, want dockerfile.v0", options.Frontend)
	}
	if got := options.FrontendAttrs["filename"]; got != "build/Dockerfile" {
		t.Fatalf("filename = %q, want the context-relative Dockerfile", got)
	}
	if got := options.FrontendAttrs["build-arg:VERSION"]; got != "1.2.3" {
		t.Fatalf("build-arg:VERSION = %q", got)
	}
	if got, ok := options.FrontendAttrs["build-arg:DEBUG"]; !ok || got != "" {
		t.Fatalf("build-arg:DEBUG = %q (present %v), want an empty value", got, ok)
	}
	if len(options.FrontendAttrs) != 3 {
		t.Fatalf("frontend attrs = %v, want only filename and the two build args", options.FrontendAttrs)
	}

	// The frontend reads the rendered Dockerfile from "dockerfile" and sources
	// from "context"; both must be mounted, and mounting nothing else keeps a stray
	// key from granting access the frontend never asked for.
	if len(options.LocalMounts) != 2 {
		t.Fatalf("local mounts = %v, want exactly context and dockerfile", options.LocalMounts)
	}
	for _, name := range []string{"context", "dockerfile"} {
		if _, ok := options.LocalMounts[name]; !ok {
			t.Fatalf("local mount %q is missing from %v", name, options.LocalMounts)
		}
	}

	if len(options.Exports) != 1 {
		t.Fatalf("exports = %v, want exactly one", options.Exports)
	}
	export := options.Exports[0]
	if export.Type != bkclient.ExporterImage {
		t.Fatalf("exporter = %q, want image", export.Type)
	}
	if got := export.Attrs[string(exptypes.OptKeyName)]; got != "registry.example.com/mcp/demo:20260101000000,registry.example.com/mcp/demo:latest" {
		t.Fatalf("exporter name = %q, want both tags", got)
	}
	if got := export.Attrs[string(exptypes.OptKeyPush)]; got != "true" {
		t.Fatalf("exporter push = %q, want true (otherwise the deployed image is never in the registry)", got)
	}
	// The registry credentials go with the session; without them a private
	// registry refuses the push.
	if len(options.Session) == 0 {
		t.Fatal("solve carries no session attachable, so the push would be anonymous")
	}
}

// TestSolveOptionsRejectsAnUnreadableContext keeps the failure at the call site
// rather than inside the gateway session, where it surfaces as
// `no access allowed to dir "context"`.
func TestSolveOptionsRejectsAnUnreadableContext(t *testing.T) {
	if _, err := solveOptions(Input{Image: "img"}, filepath.Join(t.TempDir(), "absent"), t.TempDir(), "Dockerfile"); err == nil {
		t.Fatal("a missing build context must be reported")
	}
}
