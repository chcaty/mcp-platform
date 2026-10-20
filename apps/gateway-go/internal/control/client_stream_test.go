package control

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// --- the roadmap priority 6 behaviours ------------------------------------

func TestSSEStreamAppliesSnapshotsInOrder(t *testing.T) {
	mgr := newFakeManager(t)
	for rev := int64(1); rev <= 3; rev++ {
		mgr.publish(snapshotFor(t, rev, fmt.Sprintf("srv-%d", rev)))
	}

	log := &appliedLog{}
	c := newTestClient(t, mgr.srv.URL, filepath.Join(t.TempDir(), "lkg.json"), 20*time.Millisecond)
	if err := c.Start(context.Background(), log.onSnapshot); err != nil {
		t.Fatalf("Start: %v", err)
	}

	waitFor(t, func() bool { return c.CurrentRevision() == 3 })
	assertMonotonicNoLossNoDup(t, log.versions(), []int{1, 2, 3})

	reqs := mgr.requestLog()
	if len(reqs) == 0 {
		t.Fatal("no requests seen by manager")
	}
	if reqs[0].Path != "/internal/snapshot/stream" || reqs[0].Since != 0 {
		t.Fatalf("first request = %+v, want stream with since=0", reqs[0])
	}
	if reqs[0].Instance != "test-instance" {
		t.Fatalf("instance = %q", reqs[0].Instance)
	}
	if got := reqs[0]; got.Path != "/internal/snapshot/stream" {
		t.Fatalf("client must subscribe via SSE first, got %+v", got)
	}
}

// TestSSEReconnectResumesFromLastRevision is the roadmap priority-6 core:
// the SSE stream dies mid-flight; the client must recover, resume from the
// last applied revision, and neither lose nor duplicate a snapshot. Revisions
// must stay monotonic throughout.
func TestSSEReconnectResumesFromLastRevision(t *testing.T) {
	mgr := newFakeManager(t)
	// All checksums are computed up front (see the file header): the client's
	// validation goroutine must never race test-side RoutesChecksum calls.
	snap1 := snapshotFor(t, 1, "srv-a")
	snap2 := snapshotFor(t, 2, "srv-b")
	snap3 := snapshotFor(t, 3, "srv-c")
	snap4 := snapshotFor(t, 4, "srv-d")
	snap5 := snapshotFor(t, 5, "srv-e")
	mgr.publish(snap1)
	mgr.publish(snap2)
	mgr.scriptStream(1, 2) // first connection delivers 1+2 and then DROPS

	log := &appliedLog{}
	c := newTestClient(t, mgr.srv.URL, filepath.Join(t.TempDir(), "lkg.json"), 10*time.Millisecond)
	if err := c.Start(context.Background(), log.onSnapshot); err != nil {
		t.Fatalf("Start: %v", err)
	}

	waitFor(t, func() bool { return c.CurrentRevision() == 2 })

	// While the stream is down, the manager publishes 3..5.
	mgr.publish(snap3)
	mgr.publish(snap4)
	mgr.publish(snap5)

	waitFor(t, func() bool { return c.CurrentRevision() == 5 })

	// Event semantics (SSE phase): every snapshot delivered on the stream was
	// applied exactly once — no loss, no duplication, strictly monotonic.
	//
	// State semantics (recovery phase): the polling fallback is a LATEST-STATE
	// channel, not an event log — the TS Manager /internal/snapshot returns
	// only the current snapshot and 304 otherwise
	// (the removed apps/manager/src/server.ts:137-144). Intermediate revisions 3-4 may
	// therefore be superseded by revision 5 after the drop; that is not a
	// loss of state. What must never happen: a duplicated apply, a backwards
	// revision, or failing to converge on the newest revision.
	vers := log.versions()
	for i := 1; i < len(vers); i++ {
		if vers[i] <= vers[i-1] {
			t.Fatalf("applied revisions not monotonic: %v", vers)
		}
	}
	seen := map[int]bool{}
	for _, v := range vers {
		if seen[v] {
			t.Fatalf("revision %d applied twice: %v", v, vers)
		}
		seen[v] = true
	}
	if len(vers) < 2 || vers[0] != 1 || vers[1] != 2 {
		t.Fatalf("SSE-delivered events must each be applied exactly once, got %v", vers)
	}
	if vers[len(vers)-1] != 5 {
		t.Fatalf("client did not converge on the newest revision: %v", vers)
	}

	// Every request after the drop must resume from a revision the client has
	// already applied — never from zero (no replay) and never from an unapplied
	// revision (no skip).
	waitFor(t, func() bool {
		for _, req := range mgr.requestLog() {
			if req.Since == 2 {
				return true
			}
		}
		return false
	})
	for _, req := range mgr.requestLog() {
		if req.Since < 0 || req.Since > 5 {
			t.Fatalf("request with out-of-range since=%d: %+v", req.Since, req)
		}
		if req.Since < 2 && req.Path == "/internal/snapshot" {
			t.Fatalf("recovery request replayed old state: %+v", req)
		}
	}

	// The client keeps requesting with the newest applied revision as `since`.
	last := vers[len(vers)-1]
	waitFor(t, func() bool {
		for _, req := range mgr.requestLog() {
			if req.Since == int64(last) {
				return true
			}
		}
		return false
	})
}

// TestSSEDuplicateAndStaleSnapshotsIgnored pins the no-duplication half of the
// contract: re-delivering an already-applied revision (reconnect replay) or an
// older one must not re-trigger onSnapshot.
func TestSSEDuplicateAndStaleSnapshotsIgnored(t *testing.T) {
	mgr := newFakeManager(t)
	snapA := snapshotFor(t, 1, "srv-a")
	snapB := snapshotFor(t, 2, "srv-b")
	snapC := snapshotFor(t, 3, "srv-c") // precomputed (see the file header)
	mgr.publish(snapA)
	mgr.publish(snapB)
	mgr.scriptStream(1, 2, 2, 1) // replay + regression on the wire

	log := &appliedLog{}
	c := newTestClient(t, mgr.srv.URL, filepath.Join(t.TempDir(), "lkg.json"), 10*time.Millisecond)
	if err := c.Start(context.Background(), log.onSnapshot); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitFor(t, func() bool { return c.CurrentRevision() == 2 })

	mgr.publish(snapC)
	waitFor(t, func() bool { return c.CurrentRevision() == 3 })

	got := log.versions()
	assertMonotonicNoLossNoDup(t, got, []int{1, 2, 3})
	if len(got) != 3 {
		t.Fatalf("onSnapshot called %d times (%v), want exactly 3", len(got), got)
	}
}

func TestSSEReconnectsAfterPollingFallback(t *testing.T) {
	mgr := newFakeManager(t)
	mgr.publish(snapshotFor(t, 1, "srv-a"))
	mgr.scriptStream(1) // drop immediately after the first event

	log := &appliedLog{}
	c := newTestClient(t, mgr.srv.URL, filepath.Join(t.TempDir(), "lkg.json"), 10*time.Millisecond)
	c.sseRetryInterval = 50 * time.Millisecond
	if err := c.Start(context.Background(), log.onSnapshot); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitFor(t, func() bool { return c.CurrentRevision() == 1 })

	waitFor(t, func() bool { return mgr.streamConnections() >= 2 })

	polls := 0
	for _, req := range mgr.requestLog() {
		if req.Path == "/internal/snapshot" {
			polls++
		}
	}
	if polls == 0 {
		t.Fatal("client did not fall back to polling after the SSE drop")
	}
}
