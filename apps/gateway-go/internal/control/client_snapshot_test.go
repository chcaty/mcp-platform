package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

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
