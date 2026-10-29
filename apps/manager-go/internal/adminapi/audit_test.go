package adminapi

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/mcp-platform/contracts"
	auditstore "github.com/mcp-platform/manager/internal/storage/audit"
)

func TestManagementActionsUseTheInjectedAuditStore(t *testing.T) {
	f := newAPIFixture(t, false)
	useFileConfig(t, f, filepath.Join(t.TempDir(), "config.json"))
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	f.api = New(Options{Plane: f.plane, Audit: auditstore.NewFile(path)})
	response := do(t, f.api, http.MethodPut, "/api/servers/demo", `{"displayName":"Demo","transport":"http","url":"http://demo.internal/mcp","enabled":true,"expose":true}`)
	if response.Code != http.StatusOK {
		t.Fatalf("update failed: %d %s", response.Code, response.Body.String())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var event contracts.AuditEvent
	if err := json.Unmarshal(data, &event); err != nil {
		t.Fatal(err)
	}
	if event.ServerID != "demo" || !event.Allowed || event.Subject != "platform-console" || event.Authentication == nil || event.Authentication.Mode != "console-entrypoint" {
		t.Fatalf("management audit lost its actor or outcome: %+v", event)
	}
	if event.Authentication.AuthorizationPresent || event.Authentication.BearerTokenPresent {
		t.Fatal("Console audit claimed an account or model bearer credential")
	}
}
