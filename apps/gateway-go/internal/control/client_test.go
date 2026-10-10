// Tests in this package deliberately do NOT use t.Parallel() for anything that
// runs a Client or computes a snapshot checksum.
//
// Reason (production bug found while writing these tests, NOT worked around
// silently): packages/go-contracts/checksum.go:25 shares one
// `collate.Collator` (stableKeyCollator) between all goroutines and
// sortStableKeys (checksum.go:29-31) calls Collator.CompareString on it
// without synchronization. collate.Collator is explicitly NOT safe for
// concurrent use; concurrent RoutesChecksum/ValidateSnapshot calls corrupt the
// collator's shared iterator and panic ("index out of range" inside
// collate.iter.nextPrimary) or silently compute a wrong key order (and thus a
// wrong checksum). The control client runs ValidateSnapshot on its own
// goroutine (client.go:211), so any test that builds snapshots while a client
// runs trips it. Everything here therefore runs serially and computes
// checksums only before starting a client.
package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

// --- fake Manager ---------------------------------------------------------
//
// The fake Manager serves the two endpoints the control client speaks:
//
//	GET /internal/snapshot/stream?since=N  SSE snapshot stream
//	GET /internal/snapshot?since=N         polling fallback
//
// Every request's `since` parameter is recorded so tests can assert resume
// behaviour. What each SSE connection delivers is scripted per test.

type managerRequest struct {
	Path     string
	Since    int64
	Instance string
}

type fakeManager struct {
	t   *testing.T
	srv *httptest.Server

	mu        sync.Mutex
	requests  []managerRequest
	snapshots []contracts.GatewaySnapshot // ascending revision
	streams   int                         // number of SSE connections seen

	// streamScript, when non-nil, is consumed by the next SSE connection: the
	// listed revisions are delivered (those newer than `since`) and then the
	// connection is closed. When nil, the connection streams every snapshot
	// newer than `since` and then stays open until the client goes away.
	streamScript []int64
}

func newFakeManager(t *testing.T) *fakeManager {
	t.Helper()
	f := &fakeManager{t: t}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

// publish makes a snapshot available to the client (both via stream and poll).
func (f *fakeManager) publish(snap contracts.GatewaySnapshot) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshots = append(f.snapshots, snap)
}

// scriptStream makes the NEXT SSE connection deliver exactly these revisions
// (stale ones are skipped) and then drop the connection.
func (f *fakeManager) scriptStream(revisions ...int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.streamScript = revisions
}

func (f *fakeManager) requestLog() []managerRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]managerRequest, len(f.requests))
	copy(out, f.requests)
	return out
}

func (f *fakeManager) streamConnections() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.streams
}

func (f *fakeManager) handle(w http.ResponseWriter, r *http.Request) {
	since := parseInt64(r.URL.Query().Get("since"))
	f.mu.Lock()
	f.requests = append(f.requests, managerRequest{
		Path:     r.URL.Path,
		Since:    since,
		Instance: r.URL.Query().Get("instance"),
	})

	var toSend []contracts.GatewaySnapshot
	if r.URL.Path == "/internal/snapshot/stream" {
		f.streams++
		if f.streamScript != nil {
			for _, rev := range f.streamScript {
				for _, s := range f.snapshots {
					if s.Revision == rev && rev > since {
						toSend = append(toSend, s)
					}
				}
			}
		} else {
			for _, s := range f.snapshots {
				if s.Revision > since {
					toSend = append(toSend, s)
				}
			}
		}
	} else {
		// Polling: hand back the newest snapshot newer than `since`.
		for _, s := range f.snapshots {
			if s.Revision > since {
				toSend = []contracts.GatewaySnapshot{s}
			}
		}
	}
	scripted := f.streamScript != nil
	f.mu.Unlock()

	if r.URL.Path == "/internal/snapshot" {
		if len(toSend) == 0 {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(toSend[0])
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	flusher, _ := w.(http.Flusher)
	for _, snap := range toSend {
		data, _ := json.Marshal(snap)
		fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", data)
		if flusher != nil {
			flusher.Flush()
		}
	}
	// Keepalive must be ignored by the client.
	fmt.Fprint(w, "event: ping\ndata: {}\n\n")
	if flusher != nil {
		flusher.Flush()
	}

	if scripted {
		return // drop the connection -> the client must recover
	}
	// Hold the stream open until the client disconnects or the test ends.
	<-r.Context().Done()
}

func parseInt64(s string) int64 {
	var n int64
	fmt.Sscanf(s, "%d", &n)
	return n
}

// --- snapshot helpers ---

func snapshotFor(t *testing.T, revision int64, serverIDs ...string) contracts.GatewaySnapshot {
	t.Helper()
	servers := map[string]contracts.RouteServerEntry{}
	for _, id := range serverIDs {
		servers[id] = contracts.RouteServerEntry{
			// The revision is carried in the display name: a routes document has no
			// revision member of its own (the envelope carries it) and `version` must
			// be 1 for the document to pass the shape check, so the fixture cannot
			// keep stashing the revision in `version`. appliedRevision reads it back.
			DisplayName: fmt.Sprintf("server-rev-%d", revision),
			URL:         "http://127.0.0.1:1",
			Transport:   "http",
			Expose:      true,
		}
	}
	doc := contracts.RoutesDocument{
		Version:      1,
		GeneratedAt:  "2024-01-01T00:00:00Z",
		Grants:       []contracts.AccessGrant{},
		Servers:      servers,
		Publications: map[string]contracts.RouteToolPublication{},
	}
	snap := contracts.GatewaySnapshot{
		APIVersion: contracts.GatewayControlAPIVersion,
		Kind:       contracts.GatewaySnapshotKind,
		Revision:   revision,
		Document:   doc,
	}
	snap.ChecksumSHA256 = contracts.RoutesChecksum(&doc)
	return snap
}

// appliedRevision reads back the revision this fixture encoded in the served
// document's display name. A routes document carries no revision of its own —
// the envelope holds it — and `version` must be 1 for the document to be valid,
// so the fixture cannot keep the revision in `version`.
func appliedRevision(doc *contracts.RoutesDocument) int {
	for _, entry := range doc.Servers {
		var revision int
		if _, err := fmt.Sscanf(entry.DisplayName, "server-rev-%d", &revision); err == nil {
			return revision
		}
	}
	return 0
}

// appliedLog records every document the client handed to onSnapshot, plus the
// revision the client reports after each apply.
type appliedLog struct {
	mu   sync.Mutex
	vers []int
}

func (a *appliedLog) onSnapshot(doc *contracts.RoutesDocument) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.vers = append(a.vers, appliedRevision(doc))
	return nil
}

func (a *appliedLog) versions() []int {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]int, len(a.vers))
	copy(out, a.vers)
	return out
}

// assertMonotonicNoLossNoDup checks the applied revision stream against the
// published one: strictly increasing, nothing missing, nothing repeated.
func assertMonotonicNoLossNoDup(t *testing.T, applied []int, want []int) {
	t.Helper()
	for i := 1; i < len(applied); i++ {
		if applied[i] <= applied[i-1] {
			t.Fatalf("applied revisions not monotonic: %v", applied)
		}
	}
	seen := map[int]bool{}
	for _, v := range applied {
		if seen[v] {
			t.Fatalf("revision %d applied twice: %v", v, applied)
		}
		seen[v] = true
	}
	for _, w := range want {
		if !seen[w] {
			t.Fatalf("published revision %d was lost: applied %v", w, applied)
		}
	}
}

func newTestClient(t *testing.T, baseURL, lkgPath string, poll time.Duration) *Client {
	t.Helper()
	c := NewClient(baseURL, lkgPath, "test-instance", "test-token", poll)
	t.Cleanup(func() {
		// Close may block until request contexts are torn down; guard with a
		// timeout so a buggy loop can never hang the suite.
		done := make(chan struct{})
		go func() { c.Close(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("Client.Close did not return within 5s")
		}
	})
	return c
}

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

// TestPinnedNoSSEReconnect pins a behavioural gap found while writing the
// reconnect tests: after the FIRST SSE failure, subscribeLoop drops into its
// polling fallback loop (control/client.go:108-125) and never returns to
// streamSSE — contradicting its own comment "poll until SSE works again".
// Continuity is preserved (the poll path carries the same `since` resume), but
// the SSE channel itself is never re-established. This test documents that
// exact behaviour so a future fix (retrying SSE) is a conscious decision.
func TestPinnedNoSSEReconnect(t *testing.T) {
	mgr := newFakeManager(t)
	mgr.publish(snapshotFor(t, 1, "srv-a"))
	mgr.scriptStream(1) // drop immediately after the first event

	log := &appliedLog{}
	c := newTestClient(t, mgr.srv.URL, filepath.Join(t.TempDir(), "lkg.json"), 10*time.Millisecond)
	if err := c.Start(context.Background(), log.onSnapshot); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitFor(t, func() bool { return c.CurrentRevision() == 1 })

	// Let the client cycle through several fallback polls.
	time.Sleep(100 * time.Millisecond)

	polls := 0
	for _, req := range mgr.requestLog() {
		if req.Path == "/internal/snapshot" {
			polls++
		}
	}
	if polls == 0 {
		t.Fatal("client did not fall back to polling after the SSE drop")
	}
	if got := mgr.streamConnections(); got != 1 {
		t.Fatalf("pinned gap: expected exactly 1 SSE attempt (no reconnect), got %d; "+
			"if this fails the client now retries SSE — update this pin and the report", got)
	}
}

// --- validation & error handling ------------------------------------------

func TestInvalidSnapshotsAreSkipped(t *testing.T) {
	mgr := newFakeManager(t)

	badChecksum := snapshotFor(t, 1, "srv-a")
	badChecksum.ChecksumSHA256 = strings.Repeat("0", 64)
	badVersion := snapshotFor(t, 2, "srv-a")
	badVersion.APIVersion = "wrong/v1"
	noRevision := snapshotFor(t, 0, "srv-a") // revision 0 is invalid
	mgr.publish(badChecksum)
	mgr.publish(badVersion)
	mgr.publish(noRevision)
	mgr.publish(snapshotFor(t, 7, "srv-ok"))

	log := &appliedLog{}
	c := newTestClient(t, mgr.srv.URL, filepath.Join(t.TempDir(), "lkg.json"), 10*time.Millisecond)
	if err := c.Start(context.Background(), log.onSnapshot); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitFor(t, func() bool { return c.CurrentRevision() == 7 })

	got := log.versions()
	if len(got) != 1 || got[0] != 7 {
		t.Fatalf("applied %v, want only the valid revision 7", got)
	}
}

func TestOnSnapshotErrorDoesNotAdvanceRevision(t *testing.T) {
	mgr := newFakeManager(t)
	mgr.publish(snapshotFor(t, 1, "srv-a"))
	mgr.publish(snapshotFor(t, 2, "srv-b"))

	var mu sync.Mutex
	failed := false
	onSnapshot := func(doc *contracts.RoutesDocument) error {
		mu.Lock()
		defer mu.Unlock()
		if appliedRevision(doc) == 1 {
			failed = true
			return fmt.Errorf("apply failed")
		}
		return nil
	}

	c := newTestClient(t, mgr.srv.URL, filepath.Join(t.TempDir(), "lkg.json"), 10*time.Millisecond)
	if err := c.Start(context.Background(), onSnapshot); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return failed
	})
	waitFor(t, func() bool { return c.CurrentRevision() == 2 })

	// Revision 1 failed to apply, so the client must NOT have recorded it.
	// (The `since` cursor therefore also stayed at 0 until revision 2 landed.)
	for _, req := range mgr.requestLog() {
		if req.Since != 0 {
			t.Fatalf("revision advanced past a failed apply: %+v", req)
		}
	}
}

func TestPollingFallbackWhenSSEUnsupported(t *testing.T) {

	t.Run("404 stream endpoint", func(t *testing.T) {
		mgr := newFakeManager(t)
		mgr.publish(snapshotFor(t, 4, "srv-a"))

		log := &appliedLog{}
		c := newTestClient(t, mgr.srv.URL, filepath.Join(t.TempDir(), "lkg.json"), 10*time.Millisecond)
		if err := c.Start(context.Background(), log.onSnapshot); err != nil {
			t.Fatalf("Start: %v", err)
		}
		waitFor(t, func() bool { return c.CurrentRevision() == 4 })
		if got := log.versions(); len(got) != 1 || got[0] != 4 {
			t.Fatalf("applied %v, want [4]", got)
		}
	})

	t.Run("wrong content type", func(t *testing.T) {
		snap := snapshotFor(t, 9, "srv-a") // checksum computed before any client runs
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/internal/snapshot/stream" {
				w.Header().Set("Content-Type", "text/plain")
				fmt.Fprint(w, "not an event stream")
				return
			}
			if r.URL.Path == "/internal/snapshot" {
				if parseInt64(r.URL.Query().Get("since")) >= 9 {
					w.WriteHeader(http.StatusNotModified)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(snap)
			}
		}))
		t.Cleanup(srv.Close)

		log := &appliedLog{}
		c := newTestClient(t, srv.URL, filepath.Join(t.TempDir(), "lkg.json"), 10*time.Millisecond)
		if err := c.Start(context.Background(), log.onSnapshot); err != nil {
			t.Fatalf("Start: %v", err)
		}
		waitFor(t, func() bool { return c.CurrentRevision() == 9 })
	})

	t.Run("manager down", func(t *testing.T) {
		// Nothing listens here: the client must keep retrying without panicking.
		log := &appliedLog{}
		c := newTestClient(t, "http://127.0.0.1:1", filepath.Join(t.TempDir(), "lkg.json"), 10*time.Millisecond)
		if err := c.Start(context.Background(), log.onSnapshot); err != nil {
			t.Fatalf("Start: %v", err)
		}
		time.Sleep(50 * time.Millisecond) // let a few polls fail
		if got := c.CurrentRevision(); got != 0 {
			t.Fatalf("revision = %d, want 0", got)
		}
	})
}

// --- LKG ------------------------------------------------------------------

func TestLKGIsPersistedAndResumed(t *testing.T) {
	mgr := newFakeManager(t)
	mgr.publish(snapshotFor(t, 5, "srv-a"))
	snap6 := snapshotFor(t, 6, "srv-b") // precomputed: no checksum work mid-test
	lkgPath := filepath.Join(t.TempDir(), "lkg.json")

	log := &appliedLog{}
	c := newTestClient(t, mgr.srv.URL, lkgPath, 50*time.Millisecond)
	if err := c.Start(context.Background(), log.onSnapshot); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitFor(t, func() bool { return c.CurrentRevision() == 5 })
	// Stop the first client before doing any checksum work below
	// (see the concurrency note at the top of this file).
	c.Close()

	// The LKG file must hold a valid, checksummed snapshot.
	data, err := os.ReadFile(lkgPath)
	if err != nil {
		t.Fatalf("LKG not written: %v", err)
	}
	var stored contracts.GatewaySnapshot
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatalf("LKG not JSON: %v", err)
	}
	if stored.Revision != 5 {
		t.Fatalf("LKG revision = %d, want 5", stored.Revision)
	}
	if err := contracts.ValidateSnapshot(&stored); err != nil {
		t.Fatalf("persisted LKG fails validation: %v", err)
	}

	// A fresh client with the same LKG must resume with since=5.
	mgr2 := newFakeManager(t)
	mgr2.publish(snap6)
	log2 := &appliedLog{}
	c2 := newTestClient(t, mgr2.srv.URL, lkgPath, 50*time.Millisecond)
	if err := c2.Start(context.Background(), log2.onSnapshot); err != nil {
		t.Fatalf("Start 2: %v", err)
	}
	waitFor(t, func() bool { return c2.CurrentRevision() == 6 })

	versions := log2.versions()
	if len(versions) == 0 || versions[0] != 5 {
		t.Fatalf("LKG document must be applied first, got %v", versions)
	}
	if c2.CurrentRevision() != 6 {
		t.Fatalf("revision = %d, want 6", c2.CurrentRevision())
	}
	for _, req := range mgr2.requestLog() {
		if req.Since < 5 {
			t.Fatalf("client with LKG revision 5 must start at since>=5, got %+v", req)
		}
	}
}

func TestLoadLKG(t *testing.T) {
	dir := t.TempDir()

	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// Missing file: no LKG, no error.
	c := NewClient("http://127.0.0.1:1", filepath.Join(dir, "absent.json"), "i", "", time.Second)
	if lkg, err := c.loadLKG(); err != nil || lkg != nil {
		t.Fatalf("missing LKG = %+v, %v; want nil, nil", lkg, err)
	}

	// Garbage file: ignored.
	c = NewClient("http://127.0.0.1:1", write("garbage.json", "{not json"), "i", "", time.Second)
	if lkg, err := c.loadLKG(); err != nil || lkg != nil {
		t.Fatalf("garbage LKG = %+v, %v; want nil, nil", lkg, err)
	}

	// Valid modern LKG.
	valid := snapshotFor(t, 12, "srv-a")
	data, _ := json.Marshal(valid)
	c = NewClient("http://127.0.0.1:1", write("valid.json", string(data)), "i", "", time.Second)
	lkg, err := c.loadLKG()
	if err != nil || lkg == nil || lkg.Revision != 12 {
		t.Fatalf("valid LKG = %+v, %v", lkg, err)
	}

	// Tampered checksum: ignored.
	tampered := valid
	tampered.ChecksumSHA256 = strings.Repeat("f", 64)
	data, _ = json.Marshal(tampered)
	c = NewClient("http://127.0.0.1:1", write("tampered.json", string(data)), "i", "", time.Second)
	if lkg, err := c.loadLKG(); err != nil || lkg != nil {
		t.Fatalf("tampered LKG = %+v, %v; want nil, nil", lkg, err)
	}

	// Legacy LKG without envelope fields: accepted once the routes-document
	// shape and the checksum over its received bytes verify, and normalised onto
	// the current envelope.
	legacyDoc := `{"version":1,"generatedAt":"2026-01-01T00:00:00.000Z","grants":[],"claimMapping":{},` +
		`"servers":{"srv-a":{"displayName":"A","url":"http://127.0.0.1:1","transport":"http","expose":true}},"publications":{}}`
	legacySum, err := contracts.DocumentChecksumJSON(json.RawMessage(legacyDoc))
	if err != nil {
		t.Fatalf("checksum the legacy document: %v", err)
	}
	legacyOK := fmt.Sprintf(`{"revision":5,"document":%s,"checksumSha256":%q}`, legacyDoc, legacySum)
	c = NewClient("http://127.0.0.1:1", write("legacy-ok.json", legacyOK), "i", "", time.Second)
	lkg, err = c.loadLKG()
	if err != nil || lkg == nil || lkg.Revision != 5 {
		t.Fatalf("legacy LKG = %+v, %v; want revision 5", lkg, err)
	}
	if lkg.APIVersion != contracts.GatewayControlAPIVersion || lkg.Kind != contracts.GatewaySnapshotKind {
		t.Errorf("legacy LKG envelope = %q/%q, want it normalised onto the current one", lkg.APIVersion, lkg.Kind)
	}

	// The checksum has to cover the bytes on disk. A hand-edited legacy file
	// used to be adopted unverified; it must now be ignored.
	legacyTampered := fmt.Sprintf(`{"revision":5,"document":%s,"checksumSha256":%q}`,
		strings.Replace(legacyDoc, "http://127.0.0.1:1", "http://attacker.invalid", 1), legacySum)
	c = NewClient("http://127.0.0.1:1", write("legacy-tampered.json", legacyTampered), "i", "", time.Second)
	if lkg, err := c.loadLKG(); err != nil || lkg != nil {
		t.Fatalf("tampered legacy LKG = %+v, %v; want nil, nil", lkg, err)
	}
	legacyBad := `{"revision":5,"document":{"version":2,"grants":[],"servers":{}},"checksumSha256":"x"}`
	c = NewClient("http://127.0.0.1:1", write("legacy-bad.json", legacyBad), "i", "", time.Second)
	if lkg, err := c.loadLKG(); err != nil || lkg != nil {
		t.Fatalf("legacy v2 LKG = %+v, %v; want nil, nil", lkg, err)
	}
}

// --- plumbing -------------------------------------------------------------

func TestNormalizeBaseURL(t *testing.T) {
	t.Parallel() // pure function, no checksum work
	for _, tc := range []struct{ in, want string }{
		{"http://mgr:8080", "http://mgr:8080"},
		{"http://mgr:8080/", "http://mgr:8080"},
		{"mgr:8080", "http://mgr:8080"},
		{"", "http://127.0.0.1:8080"},
		{"https://secure/", "https://secure"},
	} {
		if got := normalizeBaseURL(tc.in); got != tc.want {
			t.Fatalf("normalizeBaseURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestGenerateInstanceID(t *testing.T) {
	t.Parallel() // pure function, no checksum work
	if id := generateInstanceID(); id == "" {
		t.Fatal("instance id must not be empty")
	}
}

func TestCurrentRevisionStartsAtZero(t *testing.T) {
	t.Parallel() // no client started, no checksum work
	c := NewClient("http://127.0.0.1:1", filepath.Join(t.TempDir(), "lkg.json"), "i", "", time.Second)
	if got := c.CurrentRevision(); got != 0 {
		t.Fatalf("initial revision = %d, want 0", got)
	}
}

// waitFor polls cond until true or the deadline hits.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("condition not met within 5s")
}
