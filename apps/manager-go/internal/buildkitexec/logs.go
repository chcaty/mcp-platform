package buildkitexec

import (
	"fmt"
	"strings"
	"sync"
	"time"

	bkclient "github.com/moby/buildkit/client"
	"github.com/opencontainers/go-digest"
)

// buildLogPump renders BuildKit's solve status as the line-oriented build log
// the Console shows, and accumulates the same text so failure classification and
// the digest fallback keep working.
//
// It replaces the stdout/stderr parser that read `docker buildx --progress
// plain` output. The gateway protocol delivers the same information
// structurally, but as a stream of vertex/log records whose byte chunks are
// *not* line aligned, so this type owns the line reassembly.
type buildLogPump struct {
	mu     sync.Mutex
	onLog  func(string)
	output strings.Builder

	// index numbers vertices the way buildx's plain progress does (#1, #2, …),
	// assigned on first sight so a reader can follow a step across updates.
	index map[digest.Digest]int
	next  int
	// announced records the vertices whose header line has been written, and
	// finished those whose terminal line has been written.
	announced map[digest.Digest]bool
	finished  map[digest.Digest]bool
	started   map[digest.Digest]time.Time
	// partial holds the unterminated tail of each vertex's log stream.
	partial map[digest.Digest]string
	// statusName is the last sub-status name written per status id.
	statusName map[string]string
	// failures collects the vertex errors, which is the most actionable text a
	// failed solve produces.
	failures []string
}

// newBuildLogPump returns a pump reporting through onLog (which may be nil).
func newBuildLogPump(onLog func(string)) *buildLogPump {
	return &buildLogPump{
		onLog:      logSink(onLog),
		index:      map[digest.Digest]int{},
		announced:  map[digest.Digest]bool{},
		finished:   map[digest.Digest]bool{},
		started:    map[digest.Digest]time.Time{},
		partial:    map[digest.Digest]string{},
		statusName: map[string]string{},
	}
}

// update folds one status record into the log.
func (p *buildLogPump) update(status *bkclient.SolveStatus) {
	if status == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, vertex := range status.Vertexes {
		p.vertex(vertex)
	}
	for _, entry := range status.Statuses {
		p.status(entry)
	}
	for _, entry := range status.Logs {
		p.log(entry)
	}
	for _, warning := range status.Warnings {
		if text := strings.TrimSpace(string(warning.Short)); text != "" {
			p.emit("WARN: " + text)
		}
	}
}

// vertex writes a step's header, its terminal state and any error.
func (p *buildLogPump) vertex(vertex *bkclient.Vertex) {
	if vertex == nil {
		return
	}
	number := p.number(vertex.Digest)
	if !p.announced[vertex.Digest] {
		p.announced[vertex.Digest] = true
		if vertex.Started != nil {
			p.started[vertex.Digest] = *vertex.Started
		}
		p.emit(fmt.Sprintf("#%d %s", number, strings.TrimSpace(vertex.Name)))
	} else if vertex.Started != nil {
		if _, seen := p.started[vertex.Digest]; !seen {
			p.started[vertex.Digest] = *vertex.Started
		}
	}
	if vertex.Error != "" {
		p.failures = append(p.failures, vertex.Error)
		p.emit(fmt.Sprintf("#%d ERROR: %s", number, vertex.Error))
		return
	}
	if vertex.Completed == nil || p.finished[vertex.Digest] {
		return
	}
	p.finished[vertex.Digest] = true
	state := "DONE"
	if vertex.Cached {
		state = "CACHED"
	}
	p.emit(fmt.Sprintf("#%d %s%s", number, state, p.duration(vertex)))
}

// duration renders the elapsed time of a finished vertex, when it is known.
func (p *buildLogPump) duration(vertex *bkclient.Vertex) string {
	started, ok := p.started[vertex.Digest]
	if !ok || vertex.Completed == nil {
		return ""
	}
	elapsed := vertex.Completed.Sub(started)
	if elapsed < 0 {
		return ""
	}
	return " " + elapsed.Round(time.Millisecond).String()
}

// status writes a progress sub-status such as "transferring context: 1.2kB".
func (p *buildLogPump) status(entry *bkclient.VertexStatus) {
	if entry == nil {
		return
	}
	name := strings.TrimSpace(entry.Name)
	if name == "" || p.statusName[entry.ID] == name {
		return
	}
	p.statusName[entry.ID] = name
	p.emit(fmt.Sprintf("#%d %s", p.number(entry.Vertex), name))
}

// log appends one opaque output chunk and writes every completed line.
//
// Chunks are not line aligned — a chunk boundary is not a line boundary — so
// the unterminated tail is carried until the next chunk or flush.
func (p *buildLogPump) log(entry *bkclient.VertexLog) {
	if entry == nil || len(entry.Data) == 0 {
		return
	}
	number := p.number(entry.Vertex)
	pending := p.partial[entry.Vertex] + string(entry.Data)
	lines := strings.Split(pending, "\n")
	p.partial[entry.Vertex] = lines[len(lines)-1]
	for _, line := range lines[:len(lines)-1] {
		// `RUN` output often carries buildkit's own prefixes; only an empty line
		// is dropped, matching the previous writer's behaviour.
		if strings.TrimSpace(line) == "" {
			continue
		}
		p.emit(fmt.Sprintf("#%d %s", number, line))
	}
}

// flush writes the unterminated tails once the stream has ended.
func (p *buildLogPump) flush() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for vertex, tail := range p.partial {
		if strings.TrimSpace(tail) != "" {
			p.emit(fmt.Sprintf("#%d %s", p.number(vertex), tail))
		}
	}
	p.partial = map[digest.Digest]string{}
}

// failureSummary joins the vertex errors, most specific first.
func (p *buildLogPump) failureSummary() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.Join(p.failures, "\n")
}

// String returns everything written so far.
func (p *buildLogPump) String() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.output.String()
}

// emit records one line and forwards it to the log sink. Callers hold the lock.
func (p *buildLogPump) emit(line string) {
	p.output.WriteString(line)
	p.output.WriteString("\n")
	p.onLog(line + "\n")
}

// number returns the display number of a vertex, assigning the next one on
// first sight. Callers hold the lock.
func (p *buildLogPump) number(vertex digest.Digest) int {
	if number, ok := p.index[vertex]; ok {
		return number
	}
	p.next++
	p.index[vertex] = p.next
	return p.next
}
