package adminapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestCreateOnlyServerRegistration(t *testing.T) {
	f := newAPIFixture(t, false)
	useFileConfig(t, f, filepath.Join(t.TempDir(), "config.json"))
	handler := f.api.Handler()
	put := func(id, name string, createOnly bool) int {
		body := fmt.Sprintf(`{"displayName":%q,"transport":"http","url":"http://fixture.internal/mcp","enabled":false,"expose":false}`, name)
		req := httptest.NewRequest(http.MethodPut, "/api/servers/"+id, strings.NewReader(body))
		if createOnly {
			req.Header.Set("If-None-Match", "*")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w.Code
	}
	// demo is visible in the live registry before it has a stored override.
	if status := put("demo", "collision", true); status != http.StatusPreconditionFailed {
		t.Fatalf("registering a live route returned %d", status)
	}
	// Disabled registrations can exist on disk before discovery sees them.
	if err := f.plane.Config().SetServer(t.Context(), "stored", contracts.McpServerConfig{DisplayName: "original"}); err != nil {
		t.Fatal(err)
	}
	if status := put("stored", "collision", true); status != http.StatusPreconditionFailed || f.plane.Config().Get().MCPServers["stored"].DisplayName != "original" {
		t.Fatalf("registering a stored route returned %d", status)
	}
	type attempt struct {
		name string
		code int
	}
	results := make(chan attempt, 2)
	for _, name := range []string{"one", "two"} {
		go func() { results <- attempt{name, put("fresh", name, true)} }()
	}
	first, second := <-results, <-results
	if second.code == http.StatusOK {
		first, second = second, first
	}
	if first.code != http.StatusOK || second.code != http.StatusPreconditionFailed {
		t.Fatalf("competing registrations: %+v, %+v", first, second)
	}
	if got := f.plane.Config().Get().MCPServers["fresh"].DisplayName; got != first.name {
		t.Fatalf("stored %q, want winner %q", got, first.name)
	}
	if got := put("fresh", "updated", false); got != http.StatusOK || f.plane.Config().Get().MCPServers["fresh"].DisplayName != "updated" {
		t.Fatalf("unconditional update returned %d", got)
	}
}
