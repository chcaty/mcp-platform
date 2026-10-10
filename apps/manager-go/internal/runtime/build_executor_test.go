package runtime

// 本文件取代 build_executor_builder_test.go。
//
// 旧文件测的是 buildx 那一层：ensureBuilder / `buildx inspect` 的文本解析、
// builder 的创建与重建。这层机制已经整体删除——executor 现在直接对 BuildKit 的
// gateway 协议说话（Build 用 dockerfile.v0 frontend 求解，Status 用 Info 往返），
// 没有可创建、可检查的 builder 对象，也没有需要解析的 stdout。因此这里改为测新代码
// 真正暴露的行为：文件名解析、tag 展开、状态详情、日志泵、失败分类，以及那些在连接
// 之前就会返回的输入校验。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bkclient "github.com/moby/buildkit/client"
	"github.com/moby/buildkit/exporter/containerimage/exptypes"
	"github.com/opencontainers/go-digest"
)

// testDigest builds a vertex digest shaped like the real ones, so map keys and
// the `#N` numbering are exercised the same way a live solve exercises them.
func testDigest(seed string) digest.Digest {
	return digest.Digest("sha256:" + strings.Repeat(seed, 64))
}

// containsLine reports whether any collected log line contains want.
func containsLine(lines []string, want string) bool {
	for _, line := range lines {
		if strings.Contains(line, want) {
			return true
		}
	}
	return false
}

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
		if !equalStrings(got, testCase.want) {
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
	executor, ok := NewBuildExecutor(BuildExecutorOptions{}).(*buildkitBuildExecutor)
	if !ok {
		t.Fatal("NewBuildExecutor did not return a buildkit executor")
	}
	if got := executor.builderName(); got != "default" {
		t.Fatalf("builderName() = %q, want %q", got, "default")
	}
	if got := executor.endpoint(); !strings.Contains(got, "embedded") {
		t.Fatalf("endpoint() = %q, want the embedded BuildKit", got)
	}

	custom, ok := NewBuildExecutor(BuildExecutorOptions{Builder: "mcp-builder", Address: "tcp://buildkitd:1234"}).(*buildkitBuildExecutor)
	if !ok {
		t.Fatal("NewBuildExecutor did not return a buildkit executor")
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
	executor, ok := NewBuildExecutor(BuildExecutorOptions{Address: "://not-a-dialable-address"}).(*buildkitBuildExecutor)
	if !ok {
		t.Fatal("NewBuildExecutor did not return a buildkit executor")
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

// TestBuildLogPumpWritesAVertexHeaderOnce is the structural replacement for the
// `--progress plain` parser: BuildKit re-sends a vertex on every update, and the
// pump, not the CLI's formatter, must be what de-duplicates the header.
func TestBuildLogPumpWritesAVertexHeaderOnce(t *testing.T) {
	var lines []string
	pump := newBuildLogPump(func(line string) { lines = append(lines, line) })
	vertex := &bkclient.Vertex{Digest: testDigest("a"), Name: "load build definition"}
	pump.update(&bkclient.SolveStatus{Vertexes: []*bkclient.Vertex{vertex}})
	pump.update(&bkclient.SolveStatus{Vertexes: []*bkclient.Vertex{vertex}})
	// A fresh value object with the same digest is the same vertex.
	pump.update(&bkclient.SolveStatus{Vertexes: []*bkclient.Vertex{{Digest: testDigest("a"), Name: "load build definition"}}})

	if !equalStrings(lines, []string{"#1 load build definition\n"}) {
		t.Fatalf("forwarded lines = %#v, want the header exactly once", lines)
	}
}

// TestBuildLogPumpReportsVertexErrors pins the most actionable output of a failed
// solve: the vertex error line and the summary the executor falls back to.
func TestBuildLogPumpReportsVertexErrors(t *testing.T) {
	var lines []string
	pump := newBuildLogPump(func(line string) { lines = append(lines, line) })
	pump.update(&bkclient.SolveStatus{Vertexes: []*bkclient.Vertex{{
		Digest: testDigest("b"),
		Name:   "RUN go build ./...",
		Error:  "process \"/bin/sh -c go build ./...\" did not complete successfully: exit code: 1",
	}}})

	if !containsLine(lines, "ERROR: process") {
		t.Fatalf("forwarded lines = %#v, want an ERROR line", lines)
	}
	if !containsLine(lines, "exit code: 1") {
		t.Fatalf("forwarded lines = %#v, want the error text", lines)
	}
	if got := pump.failureSummary(); got != "process \"/bin/sh -c go build ./...\" did not complete successfully: exit code: 1" {
		t.Fatalf("failureSummary() = %q, want the vertex error", got)
	}
}

// TestBuildLogPumpReportsCompletionStates pins DONE vs CACHED, the two terminal
// lines a buildx `--progress plain` reader used to see.
func TestBuildLogPumpReportsCompletionStates(t *testing.T) {
	var lines []string
	pump := newBuildLogPump(func(line string) { lines = append(lines, line) })
	completed := time.Now()
	pump.update(&bkclient.SolveStatus{Vertexes: []*bkclient.Vertex{
		{Digest: testDigest("c"), Name: "RUN make", Completed: &completed},
		{Digest: testDigest("d"), Name: "COPY . .", Completed: &completed, Cached: true},
	}})

	if !containsLine(lines, "#1 DONE") {
		t.Fatalf("forwarded lines = %#v, want #1 DONE", lines)
	}
	if !containsLine(lines, "#2 CACHED") {
		t.Fatalf("forwarded lines = %#v, want #2 CACHED", lines)
	}
	// A second completed update for the same vertex must not repeat the terminal
	// line.
	before := len(lines)
	pump.update(&bkclient.SolveStatus{Vertexes: []*bkclient.Vertex{
		{Digest: testDigest("c"), Name: "RUN make", Completed: &completed},
	}})
	if len(lines) != before {
		t.Fatalf("forwarded lines = %#v, want no duplicate DONE", lines)
	}
}

// TestBuildLogPumpWritesEachStatusNameOnce covers the sub-status stream
// ("transferring context: 1.2kB"): a name that keeps repeating is noise, a new
// name is progress.
func TestBuildLogPumpWritesEachStatusNameOnce(t *testing.T) {
	var lines []string
	pump := newBuildLogPump(func(line string) { lines = append(lines, line) })
	vertex := testDigest("e")
	status := func(name string) *bkclient.SolveStatus {
		return &bkclient.SolveStatus{Statuses: []*bkclient.VertexStatus{{ID: "s1", Vertex: vertex, Name: name}}}
	}
	pump.update(status("transferring context"))
	pump.update(status("transferring context"))
	pump.update(status("extracting"))

	if !equalStrings(lines, []string{"#1 transferring context\n", "#1 extracting\n"}) {
		t.Fatalf("forwarded lines = %#v, want each distinct name once", lines)
	}
}

// TestBuildLogPumpReassemblesChunkedLines is the load-bearing one: the gateway
// delivers VertexLog.Data in arbitrary byte chunks, so a line can straddle two
// updates. The old writer received a byte stream from a pipe and had the same
// obligation; this pins that "hel" + "lo\n" is one line, not two.
func TestBuildLogPumpReassemblesChunkedLines(t *testing.T) {
	var lines []string
	pump := newBuildLogPump(func(line string) { lines = append(lines, line) })
	vertex := testDigest("f")
	pump.update(&bkclient.SolveStatus{Vertexes: []*bkclient.Vertex{{Digest: vertex, Name: "RUN echo"}}})
	pump.update(&bkclient.SolveStatus{Logs: []*bkclient.VertexLog{{Vertex: vertex, Data: []byte("hel")}}})
	if containsLine(lines, "hello") {
		t.Fatalf("an unterminated chunk was written as a line: %#v", lines)
	}
	pump.update(&bkclient.SolveStatus{Logs: []*bkclient.VertexLog{{Vertex: vertex, Data: []byte("lo\n")}}})

	helloLines := 0
	for _, line := range lines {
		if strings.Contains(line, "hello") {
			helloLines++
			// 泵写出的行自带换行，内容以 hello 结束。
			if !strings.HasSuffix(line, "hello\n") {
				t.Fatalf("line = %q, want it to end in hello", line)
			}
		}
	}
	if helloLines != 1 {
		t.Fatalf("forwarded lines = %#v, want exactly one reassembled hello line", lines)
	}
}

// TestBuildLogPumpFlushWritesTheUnterminatedTailOnce replaces
// TestBuildLogFlushIsIdempotent and TestBuildExecutorFlushesFinalOutputOnSuccessAndFailure:
// those drove the deleted line writer's Write/flush. The pump is the equivalent
// seam now — Build always calls flush() after the solve channel closes, on both
// the success and the failure path — so the tail must be written, and a second
// flush must not repeat it.
func TestBuildLogPumpFlushWritesTheUnterminatedTailOnce(t *testing.T) {
	var lines []string
	pump := newBuildLogPump(func(line string) { lines = append(lines, line) })
	vertex := testDigest("g")
	pump.update(&bkclient.SolveStatus{Logs: []*bkclient.VertexLog{{Vertex: vertex, Data: []byte("partial")}}})
	if len(lines) != 0 {
		t.Fatalf("an unterminated tail was written before flush: %#v", lines)
	}
	pump.flush()
	if !equalStrings(lines, []string{"#1 partial\n"}) {
		t.Fatalf("forwarded lines = %#v, want the tail after flush", lines)
	}
	pump.flush()
	if !equalStrings(lines, []string{"#1 partial\n"}) {
		t.Fatalf("forwarded lines = %#v, want flush to be idempotent", lines)
	}
}

// TestBuildLogPumpStringMatchesTheForwardedLines pins the accumulated text the
// executor uses for failure classification and the digest fallback: it is byte
// for byte what the sink received, including the warning channel.
func TestBuildLogPumpStringMatchesTheForwardedLines(t *testing.T) {
	var lines []string
	pump := newBuildLogPump(func(line string) { lines = append(lines, line) })
	vertex := testDigest("h")
	completed := time.Now()
	pump.update(&bkclient.SolveStatus{
		Vertexes: []*bkclient.Vertex{{Digest: vertex, Name: "RUN echo", Completed: &completed}},
		Statuses: []*bkclient.VertexStatus{{ID: "s1", Vertex: vertex, Name: "transferring context"}},
		Logs:     []*bkclient.VertexLog{{Vertex: vertex, Data: []byte("hello\n")}},
		Warnings: []*bkclient.VertexWarning{{Vertex: vertex, Short: []byte("cached")}},
	})

	want := []string{"#1 RUN echo\n", "#1 DONE\n", "#1 transferring context\n", "#1 hello\n", "WARN: cached\n"}
	if !equalStrings(lines, want) {
		t.Fatalf("forwarded lines = %#v, want %#v", lines, want)
	}
	if got, want := pump.String(), strings.Join(lines, ""); got != want {
		t.Fatalf("String() = %q, want the forwarded text %q", got, want)
	}
}

// TestIsRetryableBuildFailure pins the transient-vs-config failure split, and
// that an unreachable base image is not retried. Moved here from
// runtime_helpers_test.go with the gateway client's own vocabulary
// ("failed to push") added, since both wordings must keep classifying the same.
func TestIsRetryableBuildFailure(t *testing.T) {
	cases := []struct {
		name   string
		output string
		want   bool
	}{
		{name: "transient push failure", output: "pushing manifest: connection refused", want: true},
		{name: "buildkit push failure", output: "failed to push registry.local/mcp: unexpected EOF", want: true},
		{name: "rate limited", output: "unexpected status from registry: 429 Too Many Requests", want: true},
		{name: "tls misconfiguration", output: "http: server gave HTTP response to HTTPS client", want: false},
		{name: "certificate error", output: "x509: certificate signed by unknown authority", want: false},
		{
			name:   "base image unreachable",
			output: "failed to resolve source metadata for docker.io/library/node:20: i/o timeout",
			want:   false,
		},
		{
			name:   "base image metadata deadline",
			output: "failed to resolve source metadata for docker.io/library/node:20: context deadline exceeded",
			want:   false,
		},
		{name: "plain syntax error", output: "Dockerfile parse error on line 3", want: false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := isRetryableBuildFailure(testCase.output); got != testCase.want {
				t.Fatalf("isRetryableBuildFailure() = %v, want %v", got, testCase.want)
			}
		})
	}
}

// TestBuildFailureHint pins that only the base-image metadata timeout yields a
// hint, and that the hint names the image the operator has to mirror.
func TestBuildFailureHint(t *testing.T) {
	hint := buildFailureHint("failed to resolve source metadata for docker.io/library/node:20: i/o timeout")
	if hint == "" {
		t.Fatal("buildFailureHint() = empty, want an actionable hint")
	}
	if !strings.Contains(hint, "docker.io/library/node") {
		t.Fatalf("buildFailureHint() = %q, want it to name the base image", hint)
	}
	if got := buildFailureHint("pushing manifest: connection refused"); got != "" {
		t.Fatalf("buildFailureHint() = %q, want empty for a transient push failure", got)
	}
}

// TestBuildExecutorRejectsInvalidBuildInput covers the pure validation paths:
// they all return before connect(), so no buildkitd is involved. Anything past
// them would need a live gateway.
func TestBuildExecutorRejectsInvalidBuildInput(t *testing.T) {
	executor := NewBuildExecutor(BuildExecutorOptions{})
	contextDir := t.TempDir()

	notADirectory := filepath.Join(contextDir, "mcp.yaml")
	if err := os.WriteFile(notADirectory, []byte("image: x\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	outside := filepath.Join(filepath.Dir(contextDir), "outside.Dockerfile")

	cases := []struct {
		name    string
		input   BuildExecutionInput
		wantSub string
	}{
		{
			name:    "no image and no tags",
			input:   BuildExecutionInput{ContextDir: contextDir},
			wantSub: "build image is required",
		},
		{
			name:    "context is not a directory",
			input:   BuildExecutionInput{Image: "registry.local/mcp:1", ContextDir: notADirectory},
			wantSub: "is not a directory",
		},
		{
			name:    "dockerfile outside the context",
			input:   BuildExecutionInput{Image: "registry.local/mcp:1", ContextDir: contextDir, Dockerfile: outside},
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
	options, err := solveOptions(BuildExecutionInput{
		Image:      "registry.example.com/mcp/demo",
		Tags:       []string{"20260101000000", "latest"},
		Dockerfile: "build/Dockerfile",
		BuildArgs:  map[string]string{"VERSION": "1.2.3", "DEBUG": ""},
	}, contextDir, "build/Dockerfile")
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

	// The frontend reads the Dockerfile from "dockerfile" and the sources from
	// "context"; both must be mounted, and mounting nothing else keeps a stray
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
	if _, err := solveOptions(BuildExecutionInput{Image: "img"}, filepath.Join(t.TempDir(), "absent"), "Dockerfile"); err == nil {
		t.Fatal("a missing build context must be reported")
	}
}
