package resourcestore

import (
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestLearnedRetentionRunsOffWritePathAndStops(t *testing.T) {
	db := &learnedDBStub{}
	s := &Postgres{pool: db, table: "mcp_platform.learned_resource", clock: time.Now, insertChunkSize: 64, pruneInterval: 10 * time.Millisecond}
	if err := s.Remember(t.Context(), []contracts.LearnedResourceEntry{{Key: strings.Repeat("a", 64), ServerID: "s", TTLMS: 1000}}); err != nil {
		t.Fatal(err)
	}
	if len(db.execSQL) != 1 || !strings.HasPrefix(db.execSQL[0], "INSERT") {
		t.Fatalf("Remember ran retention synchronously: %v", db.execSQL)
	}
	s.startPruneMaintenance()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		db.mu.Lock()
		count := len(db.execSQL)
		db.mu.Unlock()
		if count >= 3 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db.mu.Lock()
	before := len(db.execSQL)
	db.mu.Unlock()
	if before < 3 {
		t.Fatalf("recurring cleanup never ran: %d statements", before)
	}
	time.Sleep(30 * time.Millisecond)
	db.mu.Lock()
	after := len(db.execSQL)
	db.mu.Unlock()
	if before != after {
		t.Fatal("cleanup continued after Close")
	}
}
