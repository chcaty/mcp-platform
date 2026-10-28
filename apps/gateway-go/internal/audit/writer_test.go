package audit

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-platform/contracts"
)

func TestWriterWithoutPathIsANoop(t *testing.T) {
	t.Parallel()
	w, err := NewWriter("")
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	// Must not panic and must not require Close.
	w.Write(&contracts.AuditEvent{Subject: "s", Action: "a", Allowed: true})
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestWriterAppendsJSONL(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "audit.jsonl")

	w, err := NewWriter(path)
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	w.Write(&contracts.AuditEvent{Subject: "alice", Action: "tool.call", Allowed: true})
	w.Write(&contracts.AuditEvent{Subject: "bob", Action: "tool.call", Allowed: false, Error: "denied"})
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// A second writer appends rather than truncates.
	w2, err := NewWriter(path)
	if err != nil {
		t.Fatalf("NewWriter 2: %v", err)
	}
	w2.Write(&contracts.AuditEvent{Subject: "carol", Action: "tool.list", Allowed: true})
	if err := w2.Close(); err != nil {
		t.Fatalf("Close 2: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d lines, want 3:\n%s", len(lines), data)
	}
	var first contracts.AuditEvent
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatalf("line not JSON: %v", err)
	}
	if first.Subject != "alice" || !first.Allowed {
		t.Fatalf("event 0 = %+v", first)
	}
	if first.Timestamp == "" {
		t.Fatal("Write must fill in a timestamp")
	}
	if _, err := time.Parse(time.RFC3339Nano, first.Timestamp); err != nil {
		t.Fatalf("timestamp not RFC3339Nano: %q", first.Timestamp)
	}
	var second contracts.AuditEvent
	_ = json.Unmarshal([]byte(lines[1]), &second)
	if second.Subject != "bob" || second.Allowed || second.Error != "denied" {
		t.Fatalf("event 1 = %+v", second)
	}
	var third contracts.AuditEvent
	_ = json.Unmarshal([]byte(lines[2]), &third)
	if third.Subject != "carol" {
		t.Fatalf("append failed, event 2 = %+v", third)
	}
}

func TestWriterPreservesProvidedTimestamp(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	w, err := NewWriter(path)
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	w.Write(&contracts.AuditEvent{Timestamp: "2024-01-01T00:00:00Z", Subject: "s", Action: "a", Allowed: true})
	_ = w.Close()

	data, _ := os.ReadFile(path)
	var ev contracts.AuditEvent
	_ = json.Unmarshal([]byte(strings.TrimSpace(string(data))), &ev)
	if ev.Timestamp != "2024-01-01T00:00:00Z" {
		t.Fatalf("timestamp overwritten: %q", ev.Timestamp)
	}
}

type failingWriter struct {
	closed bool
}

func (f *failingWriter) Write(p []byte) (int, error) { return 0, io.ErrClosedPipe }

func (f *failingWriter) Close() error { f.closed = true; return io.ErrClosedPipe }

// TestWriterIgnoresBackendFailures pins the contract in the Writer doc
// comment: audit failures are logged but never returned, because they must
// not fail the request.
func TestWriterIgnoresBackendFailures(t *testing.T) {
	t.Parallel()
	fw := &failingWriter{}
	w := &Writer{writers: []io.WriteCloser{fw}}
	w.Write(&contracts.AuditEvent{Subject: "s", Action: "a", Allowed: true}) // must not panic
	if err := w.Close(); err == nil {
		t.Fatal("Close must surface the backend error")
	}
	if !fw.closed {
		t.Fatal("Close must reach the backend")
	}
}

func TestWriterConcurrentWrites(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	w, err := NewWriter(path)
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				w.Write(&contracts.AuditEvent{Subject: "s", Action: "a", Allowed: true})
			}
		}(g)
	}
	wg.Wait()
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	data, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 400 {
		t.Fatalf("got %d lines, want 400", len(lines))
	}
	// Every line must still be a complete JSON document (no torn writes).
	for i, line := range lines {
		var ev contracts.AuditEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("line %d torn: %v", i, err)
		}
	}
}

// TestWriterCreatesTheAuditDirectory pins the startup fix: the writer used to
// open the JSONL file directly, so a deployment whose log directory did not
// exist yet could not start the Gateway at all.
func TestWriterCreatesTheAuditDirectory(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "missing", "nested", "audit.jsonl")

	w, err := New(Options{Path: path})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	w.Write(&contracts.AuditEvent{Subject: "alice", Action: "request.authentication", Allowed: true})
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(string(data), "request.authentication") {
		t.Fatalf("log = %s", data)
	}
}

// TestWriterStampsTheGatewaySource pins the `source` column. The Manager and the
// Gateway write into the same shared table, so an unstamped row would make the
// two indistinguishable in the Console's audit page.
func TestWriterStampsTheGatewaySource(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	w, err := NewWriter(path)
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	w.Write(&contracts.AuditEvent{Subject: "alice", Action: "tool.call", Allowed: true})
	// An explicit source is preserved: the caller knows better.
	w.Write(&contracts.AuditEvent{Source: contracts.AuditSourceManager, Subject: "bob", Action: "tool.call", Allowed: true})
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2", len(lines))
	}
	var stamped, explicit contracts.AuditEvent
	if err := json.Unmarshal([]byte(lines[0]), &stamped); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if err := json.Unmarshal([]byte(lines[1]), &explicit); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if stamped.Source != contracts.AuditSourceGateway {
		t.Errorf("source = %q, want %q", stamped.Source, contracts.AuditSourceGateway)
	}
	if explicit.Source != contracts.AuditSourceManager {
		t.Errorf("explicit source = %q, want it preserved", explicit.Source)
	}
}

// TestWriterFallsBackToTheFileWhenTheInsertFails pins the durability rule from
// audit-log.ts: a failed insert must not drop the event. The pool points at a
// closed port, so the insert fails immediately and deterministically without a
// database.
func TestWriterFallsBackToTheFileWhenTheInsertFails(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "audit.jsonl")

	poolConfig, err := pgxpool.ParseConfig("postgres://audit:audit@127.0.0.1:1/absent")
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	defer pool.Close()

	w, err := New(Options{Path: path, Pool: pool, Timeout: 500 * time.Millisecond})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	w.Write(&contracts.AuditEvent{Subject: "alice", Action: "tool.call", Allowed: true})
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the failed insert must leave the event in the file: %v", err)
	}
	if !strings.Contains(string(data), `"action":"tool.call"`) {
		t.Fatalf("log = %s", data)
	}
}

// TestWriterStampsTheConfiguredSource pins Options.Source, which was documented
// ("stamped on events that do not carry one") and then ignored: the writer always
// stamped the Gateway's own source, so an operator could not run the writer for
// another origin.
func TestWriterStampsTheConfiguredSource(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "audit.jsonl")

	w, err := New(Options{Path: path, Source: "manager"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	w.Write(&contracts.AuditEvent{Subject: "alice", Action: "tool.call", Allowed: true})
	// An event that carries its own source keeps it.
	w.Write(&contracts.AuditEvent{Source: "gateway", Subject: "bob", Action: "tool.call", Allowed: true})
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2:\n%s", len(lines), data)
	}
	for index, want := range []string{"manager", "gateway"} {
		var event contracts.AuditEvent
		if err := json.Unmarshal([]byte(lines[index]), &event); err != nil {
			t.Fatalf("line %d is not JSON: %v", index, err)
		}
		if event.Source != want {
			t.Errorf("line %d source = %q, want %q", index, event.Source, want)
		}
	}
}
