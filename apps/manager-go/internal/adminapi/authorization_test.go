package adminapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mcp-platform/manager/internal/authorization"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

func TestAuthorizationCodeHTTPWorkflow(t *testing.T) {
	f := newAPIFixture(t, false)
	service := authorization.New(docstore.NewFile("", authorization.CreateDefault, authorization.NormalizeDocument))
	f.api.authorization = service
	created := do(t, f.api, http.MethodPost, "/api/authorization-codes", `{"name":"Model","mcpIds":["svc-1"],"permissions":["deploy"]}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", created.Code, created.Body.String())
	}
	var result struct {
		Authorization authorization.Record `json:"authorization"`
		Code          string               `json:"code"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Code == "" || result.Authorization.ID == "" || created.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("creation must return the credential once without caching")
	}
	grant, err := service.Authenticate(t.Context(), result.Code)
	if err != nil || grant == nil || !grant.Allows("svc-1", "deploy") || grant.Allows("other", "deploy") {
		t.Fatalf("grant: %+v %v", grant, err)
	}
	list := do(t, f.api, http.MethodGet, "/api/authorization-codes", "")
	if list.Code != http.StatusOK || strings.Contains(list.Body.String(), result.Code) || strings.Contains(list.Body.String(), "codeHash") {
		t.Fatal("code material appeared in list")
	}
	path := "/api/authorization-codes/" + result.Authorization.ID
	if response := do(t, f.api, http.MethodPut, path, `{"enabled":false}`); response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	if grant, err := service.Authenticate(t.Context(), result.Code); err != nil || grant != nil {
		t.Fatal("disabled code remained usable")
	}
	if response := do(t, f.api, http.MethodDelete, path, ""); response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	if response := do(t, f.api, http.MethodDelete, path, ""); response.Code != http.StatusNotFound {
		t.Fatal("missing code should be 404")
	}
}

func TestModelsCannotIssueCodesAndStatusUsesPublicRequestHost(t *testing.T) {
	f := newAPIFixture(t, false)
	r := httptest.NewRequest(http.MethodPost, "/api/authorization-codes", strings.NewReader(`{}`))
	r = r.WithContext(withManagementGrant(r.Context(), &authorization.Grant{Record: authorization.Record{ID: "model", Enabled: true, MCPIDs: []string{"svc-1"}, Permissions: []string{"deploy"}}}))
	w := httptest.NewRecorder()
	f.api.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("model code signing: %d", w.Code)
	}
	r = httptest.NewRequest(http.MethodGet, "https://console.example.test:9443/api/authorization-codes/status", nil)
	w = httptest.NewRecorder()
	f.api.Handler().ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), "https://console.example.test:9443/mcp/management") {
		t.Fatal(w.Body.String())
	}
}
