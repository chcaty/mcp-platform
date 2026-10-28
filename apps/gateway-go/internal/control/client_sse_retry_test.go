package control

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestFailedSSEApplicationRetriesSameRevisionDespiteHeartbeats(t *testing.T) {
	snapshot := snapshotFor(t, 7, "local")
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var polls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/snapshot" {
			polls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(encoded)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "event: snapshot\ndata: %s\n\nevent: ping\ndata: {}\n\n", encoded)
		w.(http.Flusher).Flush()
		// No new version is published. Heartbeats keep the old stream alive,
		// so recovery must come from retrying the failed application itself.
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ticker.C:
				_, _ = fmt.Fprint(w, "event: ping\ndata: {}\n\n")
				w.(http.Flusher).Flush()
			}
		}
	}))
	defer server.Close()
	client := newTestClient(t, server.URL, filepath.Join(t.TempDir(), "lkg.json"), 10*time.Millisecond)
	client.sseIdleTimeout = 100 * time.Millisecond
	var calls atomic.Int32
	var premature atomic.Bool
	if err := client.Start(t.Context(), func(doc *contracts.RoutesDocument) error {
		if appliedRevision(doc) != 7 {
			return errors.New("unexpected revision")
		}
		if client.CurrentRevision() != 0 {
			premature.Store(true)
		}
		if calls.Add(1) == 1 {
			return errors.New("temporary route preparation timeout")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	waitFor(t, func() bool { return client.CurrentRevision() == 7 })
	if calls.Load() != 2 || polls.Load() == 0 || premature.Load() {
		t.Fatalf("recovery calls=%d polls=%d premature ACK=%v", calls.Load(), polls.Load(), premature.Load())
	}
}
