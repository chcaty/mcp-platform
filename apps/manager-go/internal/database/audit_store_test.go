package database

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestFileAuditStoreReadsRecentLinesAcrossChunks(t *testing.T) {
	store := NewFileAuditStore(filepath.Join(t.TempDir(), "audit.jsonl"))
	for _, event := range []contracts.AuditEvent{
		{Action: "first"},
		{Action: "second"},
		{Action: "third", Detail: strings.Repeat("x", 70<<10)},
	} {
		if err := store.Write(context.Background(), &event); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.Recent(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Action != "third" || got[1].Action != "second" {
		t.Fatalf("recent actions = %+v, want third then second", got)
	}
}

func TestMergeRecentAuditEventsIncludesFallbackAfterDatabaseRecovery(t *testing.T) {
	database := []contracts.AuditEvent{{Action: "latest-db", Timestamp: "2026-10-09T10:04:00Z"}, {Action: "older-db", Timestamp: "2026-10-09T10:02:00Z"}}
	fallback := []contracts.AuditEvent{{Action: "outage", Timestamp: "2026-10-09T10:03:00Z"}}
	got := mergeRecentAuditEvents(database, fallback, 2)
	if len(got) != 2 || got[0].Action != "latest-db" || got[1].Action != "outage" {
		t.Fatalf("merged actions = %+v, want latest-db then outage", got)
	}
}
