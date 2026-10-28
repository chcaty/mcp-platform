package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mcp-platform/contracts"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSSECombinesMultilineSnapshotAtEventBoundary(t *testing.T) {
	snapshot := snapshotFor(t, 7)
	encoded, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "\ufeffevent: snapshot\r\n")
		for _, line := range strings.Split(string(encoded), "\n") {
			fmt.Fprintf(w, "data: %s\r\n", line)
		}
		fmt.Fprint(w, "\r\n")
	}))
	defer server.Close()
	client := NewClient(server.URL, filepath.Join(t.TempDir(), "lkg.json"), "test", "", time.Second)
	called := 0
	_ = client.streamSSE(t.Context(), func(*contracts.RoutesDocument) error { called++; return nil })
	if called != 1 || client.CurrentRevision() != 7 {
		t.Fatalf("multiline event applied %d times at revision %d", called, client.CurrentRevision())
	}
}

func TestSSEWatchdogBoundsHeadersAndIdleBody(t *testing.T) {
	for _, headers := range []bool{false, true} {
		t.Run(map[bool]string{false: "headers", true: "idle-body"}[headers], func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if headers {
					w.Header().Set("Content-Type", "text/event-stream")
					w.WriteHeader(200)
					w.(http.Flusher).Flush()
				}
				<-r.Context().Done()
			}))
			defer server.Close()
			c := NewClient(server.URL, filepath.Join(t.TempDir(), "lkg.json"), "test", "", time.Second)
			c.sseHeaderTimeout = 20 * time.Millisecond
			c.sseIdleTimeout = 20 * time.Millisecond
			started := time.Now()
			err := c.streamSSE(t.Context(), func(*contracts.RoutesDocument) error { return nil })
			if err == nil || time.Since(started) > time.Second {
				t.Fatalf("watchdog did not terminate stream promptly: %v", err)
			}
		})
	}
}

func TestControlStatusSeparatesDesiredAndApplied(t *testing.T) {
	c := NewClient("http://127.0.0.1:1", filepath.Join(t.TempDir(), "lkg.json"), "test", "", time.Second)
	snapshot := snapshotFor(t, 7)
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.handleSnapshotData(string(data), func(*contracts.RoutesDocument) error { return errors.New("apply failed") }); err == nil {
		t.Fatal("failed apply accepted")
	}
	if c.CurrentRevision() != 0 || c.DesiredRevision() != 7 {
		t.Fatalf("applied=%d desired=%d", c.CurrentRevision(), c.DesiredRevision())
	}
	if c.LastSuccessfulContact().IsZero() {
		t.Fatal("validated control contact not recorded")
	}
	if err := c.handleSnapshotData(string(data), func(*contracts.RoutesDocument) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if c.CurrentRevision() != 7 || c.DesiredRevision() != 7 {
		t.Fatal("successful apply did not converge")
	}
}

func TestSSEHeartbeatResetsIdleWatchdog(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ticker.C:
				fmt.Fprint(w, ": ping\n\n")
				w.(http.Flusher).Flush()
			}
		}
	}))
	defer server.Close()
	c := NewClient(server.URL, filepath.Join(t.TempDir(), "lkg.json"), "test", "", time.Second)
	c.sseIdleTimeout = 50 * time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	started := time.Now()
	_ = c.streamSSE(ctx, func(*contracts.RoutesDocument) error { return nil })
	if time.Since(started) < 100*time.Millisecond {
		t.Fatal("healthy heartbeats did not reset the idle watchdog")
	}
	if c.LastSuccessfulContact().IsZero() {
		t.Fatal("heartbeats did not update last contact")
	}
}

func TestStalledSSEFallsBackToPolling(t *testing.T) {
	polled := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/snapshot/stream" {
			<-r.Context().Done()
			return
		}
		select {
		case polled <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusNotModified)
	}))
	defer server.Close()
	c := NewClient(server.URL, filepath.Join(t.TempDir(), "lkg.json"), "test", "", time.Second)
	c.sseHeaderTimeout = 20 * time.Millisecond
	if err := c.Start(t.Context(), func(*contracts.RoutesDocument) error { return nil }); err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	select {
	case <-polled:
	case <-time.After(time.Second):
		t.Fatal("stalled SSE never fell back to polling")
	}
}
