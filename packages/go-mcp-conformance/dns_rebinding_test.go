package mcpconformance

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDNSRebindingDetectsUnprotectedLocalServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	defer server.Close()
	checks := RunDNSRebinding(t.Context(), server.URL, "2026-07-28", server.Client())
	if len(checks) != 2 || checks[0].Status != "FAILURE" || checks[1].Status != "SUCCESS" {
		t.Fatalf("checks = %+v", checks)
	}
}

func TestDNSRebindingRejectsNonLocalhostURLWithoutContactingIt(t *testing.T) {
	checks := RunDNSRebinding(t.Context(), "https://example.com/mcp", "2026-07-28", nil)
	if len(checks) != 2 || checks[0].Status != "FAILURE" || checks[1].Status != "FAILURE" {
		t.Fatalf("checks = %+v", checks)
	}
}
