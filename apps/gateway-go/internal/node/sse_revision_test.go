package node

// Node-level tests for roadmap priorities 2 and 6:
//
//	priority 2 — "Gateway integration: Manager + Gateway, tool call end-to-end"
//	priority 6 — "SSE reconnect: disconnect recovery + revision continuity"
//
// The Manager side is a protocol-faithful fake over httptest (the real Go
// Manager needs a live PostgreSQL, which the environment rules forbid), and
// the downstream MCP server is a fake over httptest as well. Everything else
// is production code: control.Client's SSE subscription, Node.applySnapshot,
// the registry handshake, and the full MCP request path through Node.serve.
//
// NOTE on concurrency: as documented in internal/control/client_test.go, the
// contracts checksum collator (packages/go-contracts/checksum.go:25) is not
// goroutine-safe, so all snapshots here are checksummed before the client
// starts and these tests do not run in parallel with checksum work.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/identity"
	"github.com/mcp-platform/gateway/internal/config"
	"github.com/mcp-platform/gateway/internal/registry"
)

// --- fake Manager (SSE + polling) -----------------------------------------

type managerRequest struct {
	Path  string
	Since int64
}

type fakeManager struct {
	srv *httptest.Server

	mu           sync.Mutex
	requests     []managerRequest
	snapshots    []contracts.GatewaySnapshot
	streamScript []int64
}

func newFakeManager(t *testing.T) *fakeManager {
	t.Helper()
	f := &fakeManager{}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeManager) publish(snap contracts.GatewaySnapshot) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshots = append(f.snapshots, snap)
}

// scriptStream makes the next SSE connection deliver exactly these revisions
// and then drop.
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

func (f *fakeManager) handle(w http.ResponseWriter, r *http.Request) {
	since := parseSince(r.URL.Query().Get("since"))
	f.mu.Lock()
	f.requests = append(f.requests, managerRequest{Path: r.URL.Path, Since: since})
	var toSend []contracts.GatewaySnapshot
	if r.URL.Path == "/internal/snapshot/stream" {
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
		// Polling is latest-state (the removed apps/manager/src/server.ts:137-144).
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
	if scripted {
		return // drop the connection mid-stream
	}
	<-r.Context().Done()
}

func parseSince(s string) int64 {
	var n int64
	fmt.Sscanf(s, "%d", &n)
	return n
}

// routeSnapshot builds a valid snapshot routing to the given downstream URL.
func routeSnapshot(t *testing.T, revision int64, downstreamURL string) contracts.GatewaySnapshot {
	t.Helper()
	doc := contracts.RoutesDocument{
		ClaimMapping: identity.DefaultClaimMapping(),
		Version:      1,
		GeneratedAt:  "2024-01-01T00:00:00Z",
		Grants: []contracts.AccessGrant{{
			SubjectType: "authenticated", SubjectID: "*", ServerID: "*", Actions: []string{"discover", "call"},
		}},
		Servers: map[string]contracts.RouteServerEntry{
			"srv-1": {
				DisplayName: fmt.Sprintf("server-rev-%d", revision),
				URL:         downstreamURL,
				Transport:   "http",
				Expose:      true,
			},
		},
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

func startControl(t *testing.T, n *Node, onApply func(doc *contracts.RoutesDocument)) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var applied []int
	var mu sync.Mutex
	wrapped := func(doc *contracts.RoutesDocument) error {
		mu.Lock()
		applied = append(applied, appliedRevision(doc))
		mu.Unlock()
		if onApply != nil {
			onApply(doc)
		}
		return n.applySnapshot(doc)
	}
	if err := n.controlClient.Start(ctx, wrapped); err != nil {
		cancel()
		t.Fatalf("start control client: %v", err)
	}
	t.Cleanup(func() {
		n.controlClient.Close()
		cancel()
	})
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for i := 1; i < len(applied); i++ {
			if applied[i] <= applied[i-1] {
				t.Errorf("applied revisions not monotonic: %v", applied)
			}
		}
	})
}

func waitNode(t *testing.T, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("condition not met within 5s: %s", what)
}

// --- priority 6 ------------------------------------------------------------

func TestNodeRevisionContinuityAcrossStreamDrop(t *testing.T) {
	// Serial on purpose: see the checksum note at the top of this file.
	mgr := newFakeManager(t)
	downstream := newFakeDownstream(t)

	// All checksums happen before any client goroutine exists.
	snap1 := routeSnapshot(t, 1, downstream.srv.URL)
	snap2 := routeSnapshot(t, 2, downstream.srv.URL)
	snap3 := routeSnapshot(t, 3, downstream.srv.URL)
	mgr.publish(snap1)
	mgr.publish(snap2)
	mgr.scriptStream(1, 2) // stream delivers 1+2 and then drops

	n := newTestNode(t, func(c *config.Config) {
		c.ControlAddress = mgr.srv.URL
		c.PollInterval = 10 * time.Millisecond
	})
	startControl(t, n, nil)

	waitNode(t, func() bool { return n.controlClient.CurrentRevision() == 2 },
		"first stream revisions applied")

	// The stream is down; the manager keeps publishing.
	mgr.publish(snap3)

	waitNode(t, func() bool { return n.controlClient.CurrentRevision() == 3 },
		"recovery applied revision 3")

	// The node state reflects the NEWEST document (revision 3): the recovery
	// channel is latest-state, and no revision was duplicated or went back.
	snap := n.reg.Get("srv-1")
	if snap == nil {
		t.Fatal("srv-1 missing after recovery")
	}
	if snap.Config.DisplayName != "server-rev-3" {
		t.Fatalf("state = %q, want server-rev-3 (newest revision applied)", snap.Config.DisplayName)
	}

	// The client resumes from the last seen revision on every request.
	for _, req := range mgr.requestLog() {
		if req.Since < 0 || req.Since > 3 {
			t.Fatalf("request with out-of-range since=%d: %+v", req.Since, req)
		}
		if req.Since == 0 && req.Path == "/internal/snapshot" {
			t.Fatalf("recovery must not restart from revision 0: %+v", req)
		}
	}
	sawResume := false
	for _, req := range mgr.requestLog() {
		if req.Since == 2 {
			sawResume = true
		}
	}
	if !sawResume {
		t.Fatalf("client never resumed with since=2: %+v", mgr.requestLog())
	}

	// The node's control status reports the same continuous revision.
	w := doServe(t, n, http.MethodGet, "/internal/control-status", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("control-status = %d", w.Code)
	}
	if rev := decodeJSON(t, w)["revision"].(float64); int64(rev) != 3 {
		t.Fatalf("control-status revision = %v, want 3", rev)
	}
}

// --- priority 2 ------------------------------------------------------------

func TestNodeToolCallEndToEnd(t *testing.T) {
	// Serial on purpose: see the checksum note at the top of this file.
	mgr := newFakeManager(t)
	downstream := newFakeDownstream(t)
	snap := routeSnapshot(t, 1, downstream.srv.URL) // checksummed before start
	mgr.publish(snap)

	n := newTestNode(t, func(c *config.Config) {
		c.ControlAddress = mgr.srv.URL
		c.PollInterval = 10 * time.Millisecond
	})
	startControl(t, n, nil)

	// Manager -> Gateway: the snapshot is applied and the downstream connects.
	// Capabilities are discovered right after the status flips to connected
	// (registry.Reload), so wait for the tool to be present before calling it.
	waitNode(t, func() bool {
		s := n.reg.Get("srv-1")
		return s != nil && s.Status == registry.StatusConnected && len(s.Tools) > 0
	}, "srv-1 connected with tools after snapshot")

	// Console/MCP client -> Gateway -> downstream: full tool call.
	w := doServe(t, n, http.MethodPost, "/mcp/srv-1",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{}}}`,
		http.Header{"X-Request-ID": []string{"e2e-1"}})
	if w.Code != http.StatusOK {
		t.Fatalf("tools/call = %d %s", w.Code, w.Body.String())
	}
	env := decodeJSON(t, w)
	if env["jsonrpc"] != "2.0" || env["id"].(float64) != 1 {
		t.Fatalf("envelope = %s", w.Body.String())
	}
	result, _ := env["result"].(map[string]any)
	content, _ := result["content"].([]any)
	if len(content) != 1 || content[0].(map[string]any)["text"] != "pong" {
		t.Fatalf("tool result payload = %#v", result)
	}

	// The downstream saw the user context and request id.
	var meta map[string]any
	for _, req := range downstream.seen() {
		if req.Method == "tools/call" {
			meta, _ = req.Params["_meta"].(map[string]any)
		}
	}
	if meta == nil || meta["com.mcp-platform/request-id"] != "e2e-1" {
		t.Fatalf("_meta = %#v", meta)
	}

	// tools/list through the same path returns the discovered tool.
	w = doServe(t, n, http.MethodPost, "/mcp/srv-1",
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "echo") {
		t.Fatalf("tools/list = %d %s", w.Code, w.Body.String())
	}
}
