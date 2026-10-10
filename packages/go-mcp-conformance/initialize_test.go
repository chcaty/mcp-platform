package mcpconformance

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestLegacyInitializeChecksSessionHeaderOverHTTP(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "legacy-initialize", Version: "1"},
		&mcp.ServerOptions{SupportedProtocolVersions: []string{"2025-11-25"}})
	endpoint := httptest.NewServer(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server }, nil,
	))
	defer endpoint.Close()
	checks := RunLegacyInitialize(t.Context(), endpoint.URL, "2025-11-25", endpoint.Client())
	if len(checks) != 2 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" || len(check.SpecReferences) == 0 {
			t.Errorf("initialize check = %+v", check)
		}
	}
}

func TestVisibleASCIIRejectsSpacesControlsAndUnicode(t *testing.T) {
	for _, tc := range []struct {
		value string
		valid bool
	}{
		{"abc!~", true}, {"bad id", false}, {"bad\n", false}, {"é", false},
	} {
		if got := visibleASCIIError(tc.value) == nil; got != tc.valid {
			t.Errorf("visibleASCII(%q) valid = %v, want %v", tc.value, got, tc.valid)
		}
	}
}
