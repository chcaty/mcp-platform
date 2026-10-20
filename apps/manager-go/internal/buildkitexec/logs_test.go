package buildkitexec

import (
	"slices"
	"strings"
	"testing"
	"time"

	bkclient "github.com/moby/buildkit/client"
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

	if !slices.Equal(lines, []string{"#1 load build definition\n"}) {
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

	if !slices.Equal(lines, []string{"#1 transferring context\n", "#1 extracting\n"}) {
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
// TestBuildLogFlushIsIdempotent and TestExecutorFlushesFinalOutputOnSuccessAndFailure:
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
	if !slices.Equal(lines, []string{"#1 partial\n"}) {
		t.Fatalf("forwarded lines = %#v, want the tail after flush", lines)
	}
	pump.flush()
	if !slices.Equal(lines, []string{"#1 partial\n"}) {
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
	if !slices.Equal(lines, want) {
		t.Fatalf("forwarded lines = %#v, want %#v", lines, want)
	}
	if got, want := pump.String(), strings.Join(lines, ""); got != want {
		t.Fatalf("String() = %q, want the forwarded text %q", got, want)
	}
}
