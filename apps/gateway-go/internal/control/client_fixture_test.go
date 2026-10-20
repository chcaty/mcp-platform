package control

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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
