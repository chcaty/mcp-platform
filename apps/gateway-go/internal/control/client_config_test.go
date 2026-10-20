package control

import (
	"path/filepath"
	"testing"
	"time"
)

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

func TestSnapshotURL(t *testing.T) {
	t.Parallel()
	c := NewClient("https://manager.example/", "", "node&1 ?#+", "", time.Second)
	for _, tc := range []struct{ suffix, want string }{
		{"", "https://manager.example/internal/snapshot?since=7&instance=node%261+%3F%23%2B"},
		{"/stream", "https://manager.example/internal/snapshot/stream?since=7&instance=node%261+%3F%23%2B"},
	} {
		if got := c.snapshotURL(tc.suffix, 7); got != tc.want {
			t.Errorf("snapshotURL(%q) = %q, want %q", tc.suffix, got, tc.want)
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
