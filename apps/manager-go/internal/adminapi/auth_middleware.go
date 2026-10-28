package adminapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/mcp-platform/manager/internal/accounts"
)

const apiSessionCookie = "mcp_platform_session"

type accountContextKey struct{}

type apiRouteAccess uint8

const (
	apiSignedIn apiRouteAccess = iota
	apiPublic
	apiAdmin
	apiAdminOnWrite
	apiScopedServer
)

// registerRoute keeps the endpoint and its access policy in one declaration.
func (api *API) registerRoute(access apiRouteAccess, pattern string, handler http.HandlerFunc) {
	api.route.HandleFunc(pattern, handler)
	api.routeAccess[pattern] = access
}

func (api *API) apiAuthenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := api.route.Handler(r)
		request, ok := api.authorizeRequest(w, r, api.routeAccess[pattern])
		if ok {
			next.ServeHTTP(w, request)
		}
	})
}

func (api *API) authorizeRequest(w http.ResponseWriter, r *http.Request, access apiRouteAccess) (*http.Request, bool) {
	if api.accounts == nil || access == apiPublic {
		return r, true
	}
	cookie, err := r.Cookie(apiSessionCookie)
	if err != nil {
		apiError(w, http.StatusUnauthorized, "Authentication required")
		return nil, false
	}
	account, err := api.accounts.Authenticate(r.Context(), cookie.Value)
	if err != nil {
		api.logger.Error("management account lookup failed", "error", err)
		apiError(w, http.StatusInternalServerError, "Account service is unavailable")
		return nil, false
	}
	if account == nil {
		api.clearCookie(w, r)
		apiError(w, http.StatusUnauthorized, "Authentication required")
		return nil, false
	}
	r = r.WithContext(context.WithValue(r.Context(), accountContextKey{}, account))
	if !account.IsAdmin() && (access == apiAdmin || access == apiAdminOnWrite && r.Method != http.MethodGet) {
		apiError(w, http.StatusForbidden, "Administrator permission required")
		return nil, false
	}
	if !account.IsAdmin() && access == apiScopedServer {
		id := scopedServerID(r.URL.Path)
		if id != "" && !api.allowsServer(r, id) {
			apiError(w, http.StatusNotFound, "Unknown MCP server")
			return nil, false
		}
	}
	return r, true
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
func (api *API) currentAccount(r *http.Request) *accounts.Account {
	a, _ := r.Context().Value(accountContextKey{}).(*accounts.Account)
	return a
}
func (api *API) requireAdmin(w http.ResponseWriter, r *http.Request) bool {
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
func (api *API) allowsMCP(r *http.Request, id string) bool {
	if api.accounts == nil {
		return true
	}
	a := api.currentAccount(r)
	return a != nil && a.Allows(id)
}

func (api *API) hasAllMCPAccess(r *http.Request) bool {
	if api.accounts == nil {
		return true
	}
	account := api.currentAccount(r)
	return account != nil && account.IsAdmin()
}
func (api *API) requireMCP(w http.ResponseWriter, r *http.Request, id string) bool {
	if api.allowsMCP(r, id) {
		return true
	}
	apiError(w, http.StatusForbidden, "This account is not assigned to MCP "+id)
	return false
}
func (api *API) allowsServer(r *http.Request, id string) bool {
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
