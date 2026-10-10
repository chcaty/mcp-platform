package store

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

// --- helpers ---

func futureTS(t *testing.T, d time.Duration) string {
	t.Helper()
	return time.Now().Add(d).UTC().Format(time.RFC3339Nano)
}

func pastTS(t *testing.T, d time.Duration) string {
	t.Helper()
	return time.Now().Add(-d).UTC().Format(time.RFC3339Nano)
}

func newRecord(t *testing.T, taskID, serverID, status string) *contracts.TaskRecord {
	t.Helper()
	return &contracts.TaskRecord{
		TaskID:         taskID,
		SourceServerID: serverID,
		PodID:          "pod-1",
		OwnerHash:      "owner-" + taskID,
		Status:         status,
		CreatedAt:      futureTS(t, -time.Minute),
		UpdatedAt:      futureTS(t, -time.Minute),
		ExpiresAt:      futureTS(t, time.Hour),
	}
}

// --- CRUD ---

func TestMemoryTaskStoreSetGetRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryTaskStore()

	rec := newRecord(t, "task-1", "srv-a", contracts.TaskStatusWorking)
	rec.Result = map[string]any{"progress": 42}
	if err := s.Set(ctx, rec); err != nil {
		t.Fatalf("Set: %v", err)
	}

	got, err := s.Get(ctx, "task-1", "srv-a")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got == nil {
		t.Fatal("Get returned nil for a stored record")
	}
	if got.TaskID != "task-1" || got.SourceServerID != "srv-a" ||
		got.PodID != "pod-1" || got.Status != contracts.TaskStatusWorking ||
		got.OwnerHash != "owner-task-1" {
		t.Fatalf("Get mismatch: %+v", got)
	}

	// Records are keyed by (taskID, sourceServerID): the same task ID under a
	// different source server is a different record.
	other, err := s.Get(ctx, "task-1", "srv-b")
	if err != nil || other != nil {
		t.Fatalf("expected no record for other server, got %+v, %v", other, err)
	}
}

func TestMemoryTaskStoreGetMissingReturnsNil(t *testing.T) {
	t.Parallel()
	got, err := NewMemoryTaskStore().Get(context.Background(), "nope", "srv")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got != nil {
		t.Fatalf("expected nil record, got %+v", got)
	}
}

// TestMemoryTaskStoreGetReturnsCopy pins that Get returns a copy: mutating the
// top-level fields of the returned record must not affect what the store
// serves afterwards.
func TestMemoryTaskStoreGetReturnsCopy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryTaskStore()

	rec := newRecord(t, "task-1", "srv-a", contracts.TaskStatusWorking)
	if err := s.Set(ctx, rec); err != nil {
		t.Fatalf("Set: %v", err)
	}

	got, err := s.Get(ctx, "task-1", "srv-a")
	if err != nil || got == nil {
		t.Fatalf("Get: %v, %v", got, err)
	}
	got.TaskID = "mutated"
	got.SourceServerID = "mutated"
	got.PodID = "mutated"
	got.OwnerHash = "mutated"
	got.Status = contracts.TaskStatusFailed
	got.Error = "mutated"
	got.ExpiresAt = pastTS(t, time.Hour)
	got.Result = "replaced"

	again, err := s.Get(ctx, "task-1", "srv-a")
	if err != nil || again == nil {
		t.Fatalf("second Get: %v, %v", again, err)
	}
	if again.TaskID != "task-1" || again.SourceServerID != "srv-a" ||
		again.PodID != "pod-1" || again.OwnerHash != "owner-task-1" ||
		again.Status != contracts.TaskStatusWorking || again.Error != "" ||
		again.Result != nil {
		t.Fatalf("store record was mutated through the Get result: %+v", again)
	}
}

// TestPinnedShallowCopyOfResult pins a surprising asymmetry against the
// TypeScript reference:
//
//   - TS MemoryTaskStore.set() does `structuredClone(record)` (deep copy), so a
//     caller mutating a nested map after set() cannot affect the store
//     (the removed apps/gateway/src/task-store.ts:86).
//   - Go MemoryTaskStore.Set()/Get() copy the struct shallowly
//     (task_store.go:60, task_store.go:76): scalar fields are isolated, but a
//     nested map/slice in Result is shared between caller and store in BOTH
//     directions.
//
// The behaviour is pinned here so any future change (e.g. moving to a deep
// copy for parity with TS) is a conscious decision.
func TestPinnedShallowCopyOfResult(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryTaskStore()

	inner := map[string]any{"n": 1}
	rec := newRecord(t, "task-1", "srv-a", contracts.TaskStatusWorking)
	rec.Result = inner
	if err := s.Set(ctx, rec); err != nil {
		t.Fatalf("Set: %v", err)
	}

	// Caller mutation after Set leaks into the store (TS would not).
	inner["n"] = 99
	got, _ := s.Get(ctx, "task-1", "srv-a")
	m, _ := got.Result.(map[string]any)
	if m["n"] != 99 {
		t.Fatalf("expected aliased Result after caller mutation (pinned behaviour), got %v", m["n"])
	}

	// Store-side mutation through the Get result leaks back in as well.
	m["n"] = 7
	again, _ := s.Get(ctx, "task-1", "srv-a")
	m2, _ := again.Result.(map[string]any)
	if m2["n"] != 7 {
		t.Fatalf("expected aliased Result after Get mutation (pinned behaviour), got %v", m2["n"])
	}
}

// --- terminal status authority ---

func TestMemoryTaskStoreTerminalStatusIsAuthoritative(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryTaskStore()

	rec := newRecord(t, "task-1", "srv-a", contracts.TaskStatusWorking)
	if err := s.Set(ctx, rec); err != nil {
		t.Fatalf("Set working: %v", err)
	}

	done := newRecord(t, "task-1", "srv-a", contracts.TaskStatusCompleted)
	done.Result = map[string]any{"ok": true}
	if err := s.Set(ctx, done); err != nil {
		t.Fatalf("Set completed: %v", err)
	}

	// A later Set with "working" must not revive the terminal record.
	revive := newRecord(t, "task-1", "srv-a", contracts.TaskStatusWorking)
	revive.Result = "zombie"
	if err := s.Set(ctx, revive); err != nil {
		t.Fatalf("Set revive: %v", err)
	}

	got, _ := s.Get(ctx, "task-1", "srv-a")
	if got == nil || got.Status != contracts.TaskStatusCompleted {
		t.Fatalf("terminal record was revived: %+v", got)
	}
	if _, ok := got.Result.(map[string]any); !ok {
		t.Fatalf("terminal result was overwritten by the ignored Set: %+v", got.Result)
	}

	// Any later Set is a no-op once terminal, even with another terminal status.
	failed := newRecord(t, "task-1", "srv-a", contracts.TaskStatusFailed)
	if err := s.Set(ctx, failed); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	got, _ = s.Get(ctx, "task-1", "srv-a")
	if got.Status != contracts.TaskStatusCompleted {
		t.Fatalf("terminal record was overwritten: %+v", got)
	}
}

// A stale poll must not revive a task after another request records completion.
func TestUpdateStatusPreservesTerminalAuthority(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryTaskStore()

	rec := newRecord(t, "task-1", "srv-a", contracts.TaskStatusCompleted)
	rec.Result = map[string]any{"ok": true}
	if err := s.Set(ctx, rec); err != nil {
		t.Fatalf("Set: %v", err)
	}

	if err := s.UpdateStatus(ctx, "task-1", "srv-a", TaskStoreUpdate{
		Status: contracts.TaskStatusWorking,
		Error:  "revived through UpdateStatus",
	}); err != nil {
		t.Fatalf("UpdateStatus: %v", err)
	}

	got, _ := s.Get(ctx, "task-1", "srv-a")
	if got.Status != contracts.TaskStatusCompleted {
		t.Fatalf("terminal status was revived: %q", got.Status)
	}
	if got.Error != "" {
		t.Fatalf("stale poll changed terminal error: %q", got.Error)
	}
}

func TestMemoryTaskStoreUpdateStatus(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryTaskStore()

	rec := newRecord(t, "task-1", "srv-a", contracts.TaskStatusWorking)
	if err := s.Set(ctx, rec); err != nil {
		t.Fatalf("Set: %v", err)
	}

	before, _ := s.Get(ctx, "task-1", "srv-a")
	if err := s.UpdateStatus(ctx, "task-1", "srv-a", TaskStoreUpdate{
		Status:    contracts.TaskStatusCompleted,
		PodID:     "pod-2",
		Result:    map[string]any{"done": true},
		Error:     "",
		ExpiresAt: futureTS(t, 2*time.Hour),
	}); err != nil {
		t.Fatalf("UpdateStatus: %v", err)
	}

	after, _ := s.Get(ctx, "task-1", "srv-a")
	if after.Status != contracts.TaskStatusCompleted || after.PodID != "pod-2" {
		t.Fatalf("update not applied: %+v", after)
	}
	if after.UpdatedAt == before.UpdatedAt {
		t.Fatalf("UpdatedAt not refreshed: %q", after.UpdatedAt)
	}

	// Empty optional fields leave the stored values untouched.
	if err := s.UpdateStatus(ctx, "task-1", "srv-a", TaskStoreUpdate{
		Status: contracts.TaskStatusCompleted,
	}); err != nil {
		t.Fatalf("UpdateStatus empty: %v", err)
	}
	kept, _ := s.Get(ctx, "task-1", "srv-a")
	if kept.PodID != "pod-2" || kept.Result == nil {
		t.Fatalf("empty update fields must not clear stored values: %+v", kept)
	}

	// Unknown task: a silent no-op (matches the SQL UPDATE with no row).
	if err := s.UpdateStatus(ctx, "missing", "srv-a", TaskStoreUpdate{Status: "x"}); err != nil {
		t.Fatalf("UpdateStatus unknown: %v", err)
	}
}

// TestPinnedUpdateStatusSetsStatusUnconditionally pins that UpdateStatus
// writes Status even when the update carries an empty status string, while
// every other field is only written when non-empty/non-nil
// (task_store.go:87 vs task_store.go:88-99). Passing an update with only a
// PodID therefore blanks the status.
func TestPinnedUpdateStatusSetsStatusUnconditionally(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryTaskStore()

	rec := newRecord(t, "task-1", "srv-a", contracts.TaskStatusWorking)
	if err := s.Set(ctx, rec); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := s.UpdateStatus(ctx, "task-1", "srv-a", TaskStoreUpdate{PodID: "pod-9"}); err != nil {
		t.Fatalf("UpdateStatus: %v", err)
	}
	got, _ := s.Get(ctx, "task-1", "srv-a")
	if got.Status != "" {
		t.Fatalf("expected pinned behaviour (status blanked), got %q", got.Status)
	}
	if got.PodID != "pod-9" {
		t.Fatalf("pod not updated: %+v", got)
	}
}

// --- expiry ---

func TestMemoryTaskStoreExpiryHandling(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryTaskStore()

	live := newRecord(t, "live", "srv-a", contracts.TaskStatusWorking)
	live.ExpiresAt = futureTS(t, time.Hour)
	if err := s.Set(ctx, live); err != nil {
		t.Fatalf("Set live: %v", err)
	}

	dead := newRecord(t, "dead", "srv-a", contracts.TaskStatusWorking)
	dead.ExpiresAt = pastTS(t, time.Minute)
	if err := s.Set(ctx, dead); err != nil {
		t.Fatalf("Set dead: %v", err)
	}

	if got, _ := s.Get(ctx, "dead", "srv-a"); got != nil {
		t.Fatalf("expired record must be hidden by Get, got %+v", got)
	}
	if got, _ := s.Get(ctx, "live", "srv-a"); got == nil {
		t.Fatal("live record must be visible")
	}

	// Expired records are also excluded from the active counts.
	byServer, _ := s.CountActiveByServer(ctx)
	if byServer["srv-a"] != 1 {
		t.Fatalf("CountActiveByServer should skip expired records: %v", byServer)
	}
	byPod, _ := s.CountActiveByPod(ctx)
	if byPod["pod-1"] != 1 {
		t.Fatalf("CountActiveByPod should skip expired records: %v", byPod)
	}

	// Pinned asymmetry: the bulk sweeps do NOT consult expiry (task_store.go:151-158
	// and task_store.go:167-175 only look at Status/IDs), so the expired-but-not-yet
	// -cleaned record is swept as well.
	failed, err := s.FailTasksForServer(ctx, "srv-a", "boom")
	if err != nil || failed != 2 {
		t.Fatalf("FailTasksForServer = %d, %v; want 2 (sweeps ignore expiry)", failed, err)
	}
	if got, _ := s.Get(ctx, "dead", "srv-a"); got != nil {
		t.Fatalf("expired record must still be hidden by Get, got %+v", got)
	}

	// Cleanup removes the expired record but keeps the live one.
	removed, err := s.Cleanup(ctx)
	if err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	if removed != 1 {
		t.Fatalf("Cleanup removed %d, want 1", removed)
	}
	if got, _ := s.Get(ctx, "live", "srv-a"); got == nil {
		t.Fatal("live record must survive Cleanup")
	}
}

// TestPinnedExpiryAsymmetries pins three surprising expiry asymmetries:
//
//  1. UpdateStatus does not check expiry: it rewrites an expired record, and
//     updating ExpiresAt alone makes the record visible again without any Set.
//  2. Set() treats an expired record's terminal status as authoritative even
//     though Get() hides the record entirely.
//  3. Cleanup() deletes records whose ExpiresAt fails to parse (or is empty),
//     while Get()/CountActiveByServer()/CountActiveByPod() treat an unparseable
//     ExpiresAt as "never expires" (task_store.go:72-75 vs task_store.go:186).
func TestPinnedExpiryAsymmetries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryTaskStore()

	// Asymmetry 1: UpdateStatus revives an expired record via ExpiresAt.
	expired := newRecord(t, "expired", "srv-a", contracts.TaskStatusWorking)
	expired.ExpiresAt = pastTS(t, time.Minute)
	if err := s.Set(ctx, expired); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if got, _ := s.Get(ctx, "expired", "srv-a"); got != nil {
		t.Fatalf("record should start out hidden, got %+v", got)
	}
	if err := s.UpdateStatus(ctx, "expired", "srv-a", TaskStoreUpdate{
		Status:    contracts.TaskStatusWorking,
		ExpiresAt: futureTS(t, time.Hour),
	}); err != nil {
		t.Fatalf("UpdateStatus: %v", err)
	}
	if got, _ := s.Get(ctx, "expired", "srv-a"); got == nil {
		t.Fatal("pinned: UpdateStatus + new ExpiresAt revived the expired record")
	}

	// Asymmetry 2: terminal authority applies even to expired records.
	term := newRecord(t, "term", "srv-a", contracts.TaskStatusCompleted)
	term.ExpiresAt = pastTS(t, time.Minute)
	if err := s.Set(ctx, term); err != nil {
		t.Fatalf("Set terminal: %v", err)
	}
	if err := s.Set(ctx, newRecord(t, "term", "srv-a", contracts.TaskStatusWorking)); err != nil {
		t.Fatalf("Set working: %v", err)
	}
	// Record map still holds "completed"; only Cleanup/Get hide it.
	if got := s.records[taskKey("term", "srv-a")]; got == nil || got.Status != contracts.TaskStatusCompleted {
		t.Fatalf("pinned: Set must not overwrite even an expired terminal record: %+v", got)
	}

	// Asymmetry 3: unparseable ExpiresAt is live for readers, dead for Cleanup.
	malformed := newRecord(t, "malformed", "srv-a", contracts.TaskStatusWorking)
	malformed.ExpiresAt = "not-a-timestamp"
	if err := s.Set(ctx, malformed); err != nil {
		t.Fatalf("Set malformed: %v", err)
	}
	if got, _ := s.Get(ctx, "malformed", "srv-a"); got == nil {
		t.Fatal("pinned: Get treats unparseable ExpiresAt as non-expiring")
	}
	if counts, _ := s.CountActiveByServer(ctx); counts["srv-a"] == 0 {
		t.Fatal("pinned: counts treat unparseable ExpiresAt as non-expiring")
	}
	removed, err := s.Cleanup(ctx)
	if err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	if removed < 1 {
		t.Fatalf("pinned: Cleanup must delete records with unparseable ExpiresAt, removed=%d", removed)
	}
	if got, _ := s.Get(ctx, "malformed", "srv-a"); got != nil {
		t.Fatalf("malformed record should have been cleaned up, got %+v", got)
	}
}

func TestMemoryTaskStoreUpdateStatusExpiresAtOnlyWhenSet(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryTaskStore()

	rec := newRecord(t, "task-1", "srv-a", contracts.TaskStatusWorking)
	orig := rec.ExpiresAt
	if err := s.Set(ctx, rec); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := s.UpdateStatus(ctx, "task-1", "srv-a", TaskStoreUpdate{
		Status: contracts.TaskStatusWorking,
	}); err != nil {
		t.Fatalf("UpdateStatus: %v", err)
	}
	got, _ := s.Get(ctx, "task-1", "srv-a")
	if got.ExpiresAt != orig {
		t.Fatalf("ExpiresAt changed by an update that did not carry it: %q", got.ExpiresAt)
	}
}

// --- counts ---

func TestMemoryTaskStoreCounts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryTaskStore()

	mk := func(id, server, pod, status string) *contracts.TaskRecord {
		r := newRecord(t, id, server, status)
		r.PodID = pod
		return r
	}
	for _, r := range []*contracts.TaskRecord{
		mk("t1", "srv-a", "pod-1", contracts.TaskStatusWorking),
		mk("t2", "srv-a", "pod-2", contracts.TaskStatusWorking),
		mk("t3", "srv-b", "pod-1", contracts.TaskStatusWorking),
		mk("t4", "srv-b", "pod-3", contracts.TaskStatusCompleted), // terminal
		mk("t5", "srv-b", "", contracts.TaskStatusWorking),        // no pod
	} {
		if err := s.Set(ctx, r); err != nil {
			t.Fatalf("Set %s: %v", r.TaskID, err)
		}
	}
	// Expired working record must not count anywhere.
	expired := mk("t6", "srv-a", "pod-1", contracts.TaskStatusWorking)
	expired.ExpiresAt = pastTS(t, time.Minute)
	if err := s.Set(ctx, expired); err != nil {
		t.Fatalf("Set t6: %v", err)
	}

	byServer, err := s.CountActiveByServer(ctx)
	if err != nil {
		t.Fatalf("CountActiveByServer: %v", err)
	}
	if byServer["srv-a"] != 2 || byServer["srv-b"] != 2 {
		t.Fatalf("CountActiveByServer = %v, want srv-a:2 srv-b:2", byServer)
	}

	byPod, err := s.CountActiveByPod(ctx)
	if err != nil {
		t.Fatalf("CountActiveByPod: %v", err)
	}
	if byPod["pod-1"] != 2 || byPod["pod-2"] != 1 {
		t.Fatalf("CountActiveByPod = %v, want pod-1:2 pod-2:1", byPod)
	}
	if _, ok := byPod["pod-3"]; ok {
		t.Fatalf("terminal task must not count by pod: %v", byPod)
	}
	if _, ok := byPod[""]; ok {
		t.Fatalf("records without a pod must be skipped: %v", byPod)
	}
}

// --- bulk failure sweeps ---

func TestMemoryTaskStoreFailTasksOnPods(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryTaskStore()

	mk := func(id, pod, status string) *contracts.TaskRecord {
		r := newRecord(t, id, "srv-a", status)
		r.PodID = pod
		return r
	}
	for _, r := range []*contracts.TaskRecord{
		mk("w1", "pod-1", contracts.TaskStatusWorking),
		mk("w2", "pod-1", contracts.TaskStatusWorking),
		mk("w3", "pod-2", contracts.TaskStatusWorking),
		mk("d1", "pod-1", contracts.TaskStatusCompleted),
	} {
		if err := s.Set(ctx, r); err != nil {
			t.Fatalf("Set %s: %v", r.TaskID, err)
		}
	}

	if n, err := s.FailTasksOnPods(ctx, nil, "x"); err != nil || n != 0 {
		t.Fatalf("empty pod list should be a no-op, got %d, %v", n, err)
	}

	n, err := s.FailTasksOnPods(ctx, []string{"pod-1"}, "pod gone")
	if err != nil {
		t.Fatalf("FailTasksOnPods: %v", err)
	}
	if n != 2 {
		t.Fatalf("FailTasksOnPods = %d, want 2 (only working records on pod-1)", n)
	}
	for _, id := range []string{"w1", "w2"} {
		got, _ := s.Get(ctx, id, "srv-a")
		if got.Status != contracts.TaskStatusFailed || got.Error != "pod gone" {
			t.Fatalf("%s not failed correctly: %+v", id, got)
		}
	}
	if got, _ := s.Get(ctx, "w3", "srv-a"); got.Status != contracts.TaskStatusWorking {
		t.Fatalf("w3 must be untouched: %+v", got)
	}
	if got, _ := s.Get(ctx, "d1", "srv-a"); got.Status != contracts.TaskStatusCompleted {
		t.Fatalf("terminal record must not be flipped to failed: %+v", got)
	}

	// Second sweep finds nothing more.
	if n, err := s.FailTasksOnPods(ctx, []string{"pod-1"}, "again"); err != nil || n != 0 {
		t.Fatalf("second sweep = %d, %v; want 0", n, err)
	}
}

func TestMemoryTaskStoreFailTasksForServer(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryTaskStore()

	for _, r := range []*contracts.TaskRecord{
		newRecord(t, "a1", "srv-a", contracts.TaskStatusWorking),
		newRecord(t, "a2", "srv-a", contracts.TaskStatusWorking),
		newRecord(t, "b1", "srv-b", contracts.TaskStatusWorking),
		newRecord(t, "a3", "srv-a", contracts.TaskStatusCancelled),
	} {
		if err := s.Set(ctx, r); err != nil {
			t.Fatalf("Set %s: %v", r.TaskID, err)
		}
	}

	n, err := s.FailTasksForServer(ctx, "srv-a", "server gone")
	if err != nil {
		t.Fatalf("FailTasksForServer: %v", err)
	}
	if n != 2 {
		t.Fatalf("FailTasksForServer = %d, want 2", n)
	}
	if got, _ := s.Get(ctx, "b1", "srv-b"); got.Status != contracts.TaskStatusWorking {
		t.Fatalf("other server must be untouched: %+v", got)
	}
	if got, _ := s.Get(ctx, "a3", "srv-a"); got.Status != contracts.TaskStatusCancelled {
		t.Fatalf("terminal record must not be flipped: %+v", got)
	}
}

// --- Cleanup ---

func TestMemoryTaskStoreCleanup(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryTaskStore()

	keep := newRecord(t, "keep", "srv-a", contracts.TaskStatusCompleted)
	keep.ExpiresAt = futureTS(t, 24*time.Hour)
	old1 := newRecord(t, "old1", "srv-a", contracts.TaskStatusWorking)
	old1.ExpiresAt = pastTS(t, time.Hour)
	old2 := newRecord(t, "old2", "srv-b", contracts.TaskStatusFailed)
	old2.ExpiresAt = pastTS(t, time.Second)
	for _, r := range []*contracts.TaskRecord{keep, old1, old2} {
		if err := s.Set(ctx, r); err != nil {
			t.Fatalf("Set %s: %v", r.TaskID, err)
		}
	}

	removed, err := s.Cleanup(ctx)
	if err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	if removed != 2 {
		t.Fatalf("Cleanup removed %d, want 2", removed)
	}
	if got, _ := s.Get(ctx, "keep", "srv-a"); got == nil {
		t.Fatal("unexpired record must survive Cleanup")
	}

	// Second Cleanup is idempotent.
	if removed, err = s.Cleanup(ctx); err != nil || removed != 0 {
		t.Fatalf("second Cleanup = %d, %v; want 0", removed, err)
	}
}

func TestMemoryTaskStoreClose(t *testing.T) {
	t.Parallel()
	if err := NewMemoryTaskStore().Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

// --- concurrency (run with -race) ---

func TestMemoryTaskStoreConcurrentAccess(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := NewMemoryTaskStore()

	const goroutines = 16
	const iterations = 100

	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				id := fmt.Sprintf("task-%d", i%7)
				server := fmt.Sprintf("srv-%d", g%2)
				switch i % 6 {
				case 0:
					_ = s.Set(ctx, newRecord(t, id, server, contracts.TaskStatusWorking))
				case 1:
					_, _ = s.Get(ctx, id, server)
				case 2:
					_ = s.UpdateStatus(ctx, id, server, TaskStoreUpdate{
						Status: contracts.TaskStatusWorking,
						PodID:  fmt.Sprintf("pod-%d", g),
						Result: map[string]any{"g": g, "i": i},
					})
				case 3:
					_, _ = s.CountActiveByServer(ctx)
					_, _ = s.CountActiveByPod(ctx)
				case 4:
					_, _ = s.FailTasksOnPods(ctx, []string{fmt.Sprintf("pod-%d", g%3)}, "swept")
				default:
					_, _ = s.Cleanup(ctx)
				}
			}
		}(g)
	}
	wg.Wait()

	// The store must still respond consistently after the storm.
	if _, err := s.CountActiveByServer(ctx); err != nil {
		t.Fatalf("CountActiveByServer after burst: %v", err)
	}
	if _, err := s.Cleanup(ctx); err != nil {
		t.Fatalf("Cleanup after burst: %v", err)
	}

	// Terminal authority still holds after concurrent writes.
	final := newRecord(t, "final", "srv-x", contracts.TaskStatusCompleted)
	if err := s.Set(ctx, final); err != nil {
		t.Fatalf("Set final: %v", err)
	}
	var revivers sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		revivers.Add(1)
		go func() {
			defer revivers.Done()
			for i := 0; i < 20; i++ {
				_ = s.Set(ctx, newRecord(t, "final", "srv-x", contracts.TaskStatusWorking))
			}
		}()
	}
	revivers.Wait()
	got, _ := s.Get(ctx, "final", "srv-x")
	if got == nil || got.Status != contracts.TaskStatusCompleted {
		t.Fatalf("terminal record lost under concurrent revive attempts: %+v", got)
	}
}

// TaskStoreCompileCheck asserts the memory store satisfies the shared
// interface used by the node package.
func TestTaskStoreInterfaceCompliance(t *testing.T) {
	t.Parallel()
	var _ TaskStore = NewMemoryTaskStore()
}
