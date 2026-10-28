package audit

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

// TestFileConfigStoreSeedsAndPersists covers the DATA_BACKEND=json default: with
// only a PostgreSQL implementation, PUT /api/servers/:id answered 503 and a
// default deployment could not register a server at all.
// TestFileAuditStoreAppendsAndReadsNewestFirst covers the JSONL sink a deployment
// without a database uses, and which the PostgreSQL store now falls back to.
func TestFileAuditStoreAppendsAndReadsNewestFirst(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	store := NewFile(path)

	// A missing file is an empty history, not an error.
	events, err := store.Recent(ctx, 10)
	if err != nil {
		t.Fatalf("Recent on a missing file: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("events = %v, want none", events)
	}

	for _, action := range []string{"first", "second", "third"} {
		if err := store.Write(ctx, &contracts.AuditEvent{Action: action, Allowed: true}); err != nil {
			t.Fatalf("Write(%s): %v", action, err)
		}
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %d, want 3", len(lines))
	}
	var first contracts.AuditEvent
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if first.Source != contracts.AuditSourceManager || first.Timestamp == "" {
		t.Fatalf("event not stamped: %+v", first)
	}

	recent, err := store.Recent(ctx, 2)
	if err != nil {
		t.Fatalf("Recent: %v", err)
	}
	// The last `limit` lines, newest first — the TypeScript readFile contract.
	if len(recent) != 2 || recent[0].Action != "third" || recent[1].Action != "second" {
		t.Fatalf("recent = %+v, want [third second]", recent)
	}
}
