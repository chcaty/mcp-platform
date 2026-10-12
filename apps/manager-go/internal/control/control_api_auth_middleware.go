package control

import (
	"context"
	"net/http"
	"strings"

	"github.com/mcp-platform/manager/internal/accounts"
)

const apiSessionCookie = "mcp_platform_session"

type accountContextKey struct{}

func (api *ControlAPI) apiAuthenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		public := r.URL.Path == "/health" || r.URL.Path == "/api/auth/status" || r.URL.Path == "/api/auth/setup" || r.URL.Path == "/api/auth/login"
		if api.accounts == nil || public {
			next.ServeHTTP(w, r)
			return
		}
		cookie, err := r.Cookie(apiSessionCookie)
		if err != nil {
			apiError(w, http.StatusUnauthorized, "Authentication required")
			return
		}
		account, err := api.accounts.Authenticate(r.Context(), cookie.Value)
		if err != nil {
			api.logger.Error("management account lookup failed", "error", err)
			apiError(w, http.StatusInternalServerError, "Account service is unavailable")
			return
		}
		if account == nil {
			api.clearCookie(w, r)
			apiError(w, http.StatusUnauthorized, "Authentication required")
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), accountContextKey{}, account))
		if !account.IsAdmin() && adminOnlyRequest(r) {
			apiError(w, http.StatusForbidden, "Administrator permission required")
			return
		}
		if !account.IsAdmin() {
			if id := scopedServerID(r.URL.Path); id != "" && !api.allowsServer(r, id) {
				apiError(w, http.StatusNotFound, "Unknown MCP server")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
func (api *ControlAPI) currentAccount(r *http.Request) *accounts.Account {
	a, _ := r.Context().Value(accountContextKey{}).(*accounts.Account)
	return a
}
func (api *ControlAPI) requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	if api.accounts == nil {
		return true
	}
	a := api.currentAccount(r)
	if a == nil || !a.IsAdmin() {
		apiError(w, http.StatusForbidden, "Administrator permission required")
		return false
	}
	return true
}
func (api *ControlAPI) allowsMCP(r *http.Request, id string) bool {
	if api.accounts == nil {
		return true
	}
	a := api.currentAccount(r)
	return a != nil && a.Allows(id)
}

func (api *ControlAPI) hasAllMCPAccess(r *http.Request) bool {
	if api.accounts == nil {
		return true
	}
	account := api.currentAccount(r)
	return account != nil && account.IsAdmin()
}
func (api *ControlAPI) requireMCP(w http.ResponseWriter, r *http.Request, id string) bool {
	if api.allowsMCP(r, id) {
		return true
	}
	apiError(w, http.StatusForbidden, "This account is not assigned to MCP "+id)
	return false
}
func adminOnlyRequest(r *http.Request) bool {
	p := r.URL.Path
	if strings.HasPrefix(p, "/api/accounts") || p == "/api/access-grants" || p == "/api/audit" || p == "/api/external-servers" || strings.HasPrefix(p, "/api/tool-publications") {
		return true
	}
	if strings.HasPrefix(p, "/api/repositories") && r.Method != http.MethodGet {
		return true
	}
	if strings.HasPrefix(p, "/api/repositories/") && strings.HasSuffix(p, "/ssh-key") {
		return true
	}
	if p == "/api/settings/ssh-public-key" || p == "/api/settings/infra-status" {
		return true
	}
	return false
}
func scopedServerID(path string) string {
	for _, prefix := range []string{"/api/servers/", "/api/playground/"} {
		if strings.HasPrefix(path, prefix) {
			rest := strings.TrimPrefix(path, prefix)
			if i := strings.Index(rest, "/"); i >= 0 {
				return rest[:i]
			}
			return rest
		}
	}
	return ""
}

func (api *ControlAPI) allowsServer(r *http.Request, id string) bool {
	if api.allowsMCP(r, id) {
		return true
	}
	if api.plane != nil && api.plane.ServiceCatalog() != nil {
		if e := api.plane.ServiceCatalog().Get(id); e != nil {
			for _, o := range e.Origins {
				if o.McpID != "" && api.allowsMCP(r, o.McpID) {
					return true
				}
			}
		}
	}
	return false
}
