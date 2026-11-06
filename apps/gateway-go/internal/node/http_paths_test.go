package node

import (
	"net/http"
	"testing"
)

// --- path helpers ----------------------------------------------------------

func TestExtractServerID(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ path, want string }{
		{"/mcp", ""},
		{"/mcp/", ""},
		{"/mcp/srv-1", "srv-1"},
		{"/mcp/srv-1/", "srv-1"},
		{"/mcp/srv-1/tasks/get", "srv-1"},
		{"/mcp/publish", ""},
		{"/mcp/publish/pub-1", ""}, // "publish" is never a server id
	} {
		if got := extractServerID(tc.path); got != tc.want {
			t.Fatalf("extractServerID(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestExtractPublicationID(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ path, want string }{
		{"/mcp/publish/pub-1", "pub-1"},
		{"/mcp/publish/pub-1/", "pub-1"},
		{"/mcp/publish/", ""},
		{"/mcp/publish/a/b", ""},
		{"/mcp/srv-1", ""},
		{"/mcp", ""},
	} {
		if got := extractPublicationID(tc.path); got != tc.want {
			t.Fatalf("extractPublicationID(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestExtractBearer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{"Bearer token", "token"},
		{"Bearer   spaced  ", "spaced"},
		{"bearer lower", ""}, // scheme match is case-sensitive (pinned)
		{"Basic abc", ""},
		{"", ""},
	} {
		if got := extractBearer(tc.in); got != tc.want {
			t.Fatalf("extractBearer(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestIsMCPPath(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]bool{
		"/mcp": true, "/mcp/": true, "/mcp/srv": true,
		"/health": false, "/mcpx": false, "/": false, "/api/mcp": false,
	} {
		if got := isMCPPath(path); got != want {
			t.Fatalf("isMCPPath(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestIsDownloadPath(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ path, want string }{
		{"/mcp/srv-1/_download", "srv-1"},
		{"/mcp/srv-1/nested/_download", ""}, // nested is not a server id
		{"/mcp/srv-1/download", ""},
		{"/other/srv-1/_download", ""},
		// "/mcp/_download" is covered by TestPinnedIsDownloadPathPanics below.
	} {
		if got := isDownloadPath(tc.path); got != tc.want {
			t.Fatalf("isDownloadPath(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

// TestIsDownloadPathGuardsShortPaths asserts the download-route matcher never
// panics and only accepts a well-formed /mcp/:id/_download.
//
// It used to slice `path[5 : len(path)-10]` after only checking the prefix and
// suffix, so "/mcp/_download" (len 14) evaluated to path[5:4] and panicked with
// "slice bounds out of range". serve() calls isDownloadPath on EVERY request
// before authentication, so an unauthenticated GET /mcp/_download crashed the
// request handler — a remote denial of service. The length is now checked
// before slicing.
func TestIsDownloadPathGuardsShortPaths(t *testing.T) {
	t.Parallel()
	cases := []struct {
		path string
		want string
	}{
		{"/mcp/weather/_download", "weather"},
		{"/mcp/a/_download", "a"},
		// The panic case: the two ends overlap.
		{"/mcp/_download", ""},
		// Too short to contain an id at all.
		{"/_download", ""},
		{"/mcp/", ""},
		{"/mcp/x", ""},
		// Malformed ids.
		{"/mcp//_download", ""},
		{"/mcp/a/b/_download", ""},
		{"/mcp/a/_downloads", ""},
		{"/other/a/_download", ""},
		{"/mcp/a/_download/extra", ""},
	}
	for _, tc := range cases {
		// Any panic here fails the test: the matcher must be total.
		if got := isDownloadPath(tc.path); got != tc.want {
			t.Errorf("isDownloadPath(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestFlattenHeaders(t *testing.T) {
	t.Parallel()
	h := http.Header{}
	h.Add("X-Multi", "first")
	h.Add("X-Multi", "second")
	h.Add("Authorization", "Bearer x")
	got := flattenHeaders(h)
	if got["x-multi"] != "first" {
		t.Fatalf("flattenHeaders = %v", got)
	}
	if got["authorization"] != "Bearer x" {
		t.Fatalf("flattenHeaders = %v", got)
	}
}
