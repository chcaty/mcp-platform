package control

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/manager/internal/accounts"
)

func TestStandaloneAccountsAuthenticateAndScopeTheControlAPI(t *testing.T) {
	fixture := newAPIFixture(t, false)
	accountService := accounts.New(accounts.NewFileRepository(filepath.Join(t.TempDir(), "accounts.json")))
	if err := accountService.Load(context.Background()); err != nil {
		t.Fatalf("load accounts: %v", err)
	}
	api := NewControlAPI(ControlAPIOptions{Plane: fixture.plane, Accounts: accountService})
	request := func(method, target, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		var reader io.Reader
		if body != "" {
			reader = strings.NewReader(body)
		}
		r := httptest.NewRequest(method, target, reader)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		api.Handler().ServeHTTP(w, r)
		return w
	}

	status := request(http.MethodGet, "/api/auth/status", "", nil)
	if status.Code != http.StatusOK || decodeObject(t, status)["initialized"] != false {
		t.Fatalf("initial auth status = %d %s", status.Code, status.Body.String())
	}
	requireError(t, request(http.MethodGet, "/api/servers", "", nil), http.StatusUnauthorized, "Authentication required")

	setup := request(http.MethodPost, "/api/auth/setup", `{"username":"platform-admin","displayName":"管理员","password":"password-1"}`, nil)
	if setup.Code != http.StatusCreated {
		t.Fatalf("setup = %d %s", setup.Code, setup.Body.String())
	}
	cookies := setup.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != apiSessionCookie || !cookies[0].HttpOnly {
		t.Fatalf("setup cookies = %+v", cookies)
	}
	adminCookie := cookies[0]

	created := request(http.MethodPost, "/api/accounts", `{"username":"project-one","password":"password-2","role":"project","mcpIds":["demo"]}`, adminCookie)
	if created.Code != http.StatusCreated {
		t.Fatalf("create project account = %d %s", created.Code, created.Body.String())
	}
	login := request(http.MethodPost, "/api/auth/login", `{"username":"project-one","password":"password-2"}`, nil)
	if login.Code != http.StatusOK {
		t.Fatalf("project login = %d %s", login.Code, login.Body.String())
	}
	projectCookie := login.Result().Cookies()[0]

	requireError(t, request(http.MethodGet, "/api/accounts", "", projectCookie), http.StatusForbidden, "Administrator permission required")
	requireError(t, request(http.MethodGet, "/api/settings/infra-status", "", projectCookie), http.StatusForbidden, "Administrator permission required")
	requireError(t, request(http.MethodGet, "/api/repositories/repo-1/ssh-key", "", projectCookie), http.StatusForbidden, "Administrator permission required")
	for _, test := range []struct {
		name, method, path string
		status             int
		message            string
	}{
		{"repository write", http.MethodPut, "/api/repositories/repo-1", http.StatusForbidden, "Administrator permission required"},
		{"repository sync", http.MethodPost, "/api/repositories/repo-1/sync", http.StatusForbidden, "Administrator permission required"},
		{"publication", http.MethodGet, "/api/tool-publications", http.StatusForbidden, "Administrator permission required"},
		{"playground scope", http.MethodPost, "/api/playground/offdemo/tools/demo/call", http.StatusNotFound, "Unknown MCP server"},
	} {
		t.Run(test.name, func(t *testing.T) {
			requireError(t, request(test.method, test.path, "", projectCookie), test.status, test.message)
		})
	}
	requireError(t, request(http.MethodGet, "/api/repositories/repo-1/sync", "", projectCookie), http.StatusMethodNotAllowed, "Method not allowed")
	requireError(t, request(http.MethodGet, "/api/unknown", "", projectCookie), http.StatusNotFound, "Not found")
	requireError(t, request(http.MethodGet, "/api/unknown", "", nil), http.StatusUnauthorized, "Authentication required")
	requireError(t, request(http.MethodPost, "/api/deployments", `{"repoId":"repo-1","mcpId":"demo","tag":"latest","id":"dep-1"}`, projectCookie), http.StatusForbidden, "This account is not assigned to MCP svc-1")
	requireError(t, request(http.MethodPost, "/api/pipelines", `{"repoId":"repo-1","mcpId":"demo","id":"dep-1"}`, projectCookie), http.StatusForbidden, "This account is not assigned to MCP svc-1")
	servers := decodeArray(t, request(http.MethodGet, "/api/servers", "", projectCookie))
	if len(servers) != 1 || servers[0].(map[string]any)["id"] != "demo" {
		t.Fatalf("scoped servers = %#v, want demo only", servers)
	}
	requireError(t, request(http.MethodGet, "/api/servers/offdemo/check", "", projectCookie), http.StatusNotFound, "Unknown MCP server")
	me := decodeObject(t, request(http.MethodGet, "/api/me", "", projectCookie))
	if me["role"] != "project" || me["canManage"] != false || me["id"] == "" {
		t.Fatalf("project /me = %#v", me)
	}
	if _, leaked := me["issuer"]; leaked {
		t.Fatalf("management /me leaked MCP UserContext fields: %#v", me)
	}
}
