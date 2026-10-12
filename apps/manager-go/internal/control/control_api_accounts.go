package control

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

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

func (api *ControlAPI) apiAuthStatus(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) {
		return
	}
	initialized := api.accounts == nil
	var account *accounts.Account
	if api.accounts != nil {
		var err error
		initialized, err = api.accounts.Initialized(r.Context())
		if err != nil {
			api.logger.Error("read management account status", "error", err)
			apiError(w, http.StatusInternalServerError, "Account service is unavailable")
			return
		}
		if c, e := r.Cookie(apiSessionCookie); e == nil {
			account, err = api.accounts.Authenticate(r.Context(), c.Value)
			if err != nil {
				api.logger.Error("read management session", "error", err)
				apiError(w, http.StatusInternalServerError, "Account service is unavailable")
				return
			}
		}
	}
	apiWriteJSON(w, http.StatusOK, map[string]any{"initialized": initialized, "authenticated": api.accounts == nil || account != nil, "account": account})
}

type authInput struct {
	Username    string `json:"username"`
	Password    string `json:"password"`
	DisplayName string `json:"displayName"`
}

func (api *ControlAPI) apiAuthSetup(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPost) {
		return
	}
	if api.accounts == nil {
		apiError(w, http.StatusConflict, "Account service is disabled")
		return
	}
	var in authInput
	if !api.decodeAccountBody(w, r, &in) {
		return
	}
	release, allowed := api.acquireLogin(w, r, in.Username)
	if !allowed {
		return
	}
	defer release()
	if _, err := api.accounts.Setup(r.Context(), accounts.CreateInput{Username: in.Username, Password: in.Password, DisplayName: in.DisplayName}); err != nil {
		accountError(w, err)
		return
	}
	a, t, err := api.accounts.Login(r.Context(), in.Username, in.Password)
	if err != nil {
		accountError(w, err)
		return
	}
	api.setCookie(w, r, t)
	apiWriteJSON(w, http.StatusCreated, a)
}
func (api *ControlAPI) apiAuthLogin(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPost) {
		return
	}
	if api.accounts == nil {
		apiError(w, http.StatusConflict, "Account service is disabled")
		return
	}
	var in authInput
	if !api.decodeAccountBody(w, r, &in) {
		return
	}
	release, allowed := api.acquireLogin(w, r, in.Username)
	if !allowed {
		return
	}
	defer release()
	a, t, err := api.accounts.Login(r.Context(), in.Username, in.Password)
	if err != nil {
		accountError(w, err)
		return
	}
	api.setCookie(w, r, t)
	apiWriteJSON(w, http.StatusOK, a)
}
func (api *ControlAPI) apiAuthLogout(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPost) {
		return
	}
	if c, e := r.Cookie(apiSessionCookie); e == nil && api.accounts != nil {
		_ = api.accounts.Logout(r.Context(), c.Value)
	}
	api.clearCookie(w, r)
	apiWriteJSON(w, 200, map[string]bool{"ok": true})
}
func (api *ControlAPI) decodeAccountBody(w http.ResponseWriter, r *http.Request, target any) bool {
	body, ok := api.apiReadBodyOrFail(w, r)
	if !ok {
		return false
	}
	if err := apiDecodeInto(body, target); err != nil {
		apiError(w, http.StatusBadRequest, "Invalid account request")
		return false
	}
	return true
}

type createAccountInput struct {
	Username    string        `json:"username"`
	DisplayName string        `json:"displayName"`
	Password    string        `json:"password"`
	Role        accounts.Role `json:"role"`
	Enabled     *bool         `json:"enabled"`
	MCPIDs      []string      `json:"mcpIds"`
}
type updateAccountInput struct {
	Username    *string        `json:"username"`
	DisplayName *string        `json:"displayName"`
	Password    *string        `json:"password"`
	Role        *accounts.Role `json:"role"`
	Enabled     *bool          `json:"enabled"`
	MCPIDs      *[]string      `json:"mcpIds"`
}

func (api *ControlAPI) apiAccounts(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet, http.MethodPost) || !api.requireAdmin(w, r) {
		return
	}
	if r.Method == http.MethodGet {
		items, err := api.accounts.List(r.Context())
		if err != nil {
			api.logger.Error("list management accounts", "error", err)
			apiError(w, http.StatusInternalServerError, "Account service is unavailable")
			return
		}
		apiWriteJSON(w, 200, items)
		return
	}
	var in createAccountInput
	if !api.decodeAccountBody(w, r, &in) {
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	a, err := api.accounts.Create(r.Context(), accounts.CreateInput{Username: in.Username, DisplayName: in.DisplayName, Password: in.Password, Role: in.Role, Enabled: enabled, MCPIDs: in.MCPIDs})
	if err != nil {
		accountError(w, err)
		return
	}
	apiWriteJSON(w, 201, a)
}
func (api *ControlAPI) apiAccount(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPut, http.MethodDelete) || !api.requireAdmin(w, r) {
		return
	}
	id := r.PathValue("id")
	if r.Method == http.MethodDelete {
		if err := api.accounts.Delete(r.Context(), id); err != nil {
			accountError(w, err)
			return
		}
		apiWriteJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	var in updateAccountInput
	if !api.decodeAccountBody(w, r, &in) {
		return
	}
	a, err := api.accounts.Update(r.Context(), id, accounts.UpdateInput{Username: in.Username, DisplayName: in.DisplayName, Password: in.Password, Role: in.Role, Enabled: in.Enabled, MCPIDs: in.MCPIDs})
	if err != nil {
		accountError(w, err)
		return
	}
	apiWriteJSON(w, 200, a)
}

func accountError(w http.ResponseWriter, err error) {
	status := 400
	switch {
	case errors.Is(err, accounts.ErrCredentials):
		status = 401
	case errors.Is(err, accounts.ErrNotFound):
		status = 404
	case errors.Is(err, accounts.ErrInitialized), errors.Is(err, accounts.ErrUsernameExists), errors.Is(err, accounts.ErrLastAdmin):
		status = 409
	}
	apiError(w, status, err.Error())
}
func (api *ControlAPI) setCookie(w http.ResponseWriter, r *http.Request, t string) {
	http.SetCookie(w, &http.Cookie{Name: apiSessionCookie, Value: t, Path: "/", HttpOnly: true, Secure: secureCookie(r), SameSite: http.SameSiteLaxMode, MaxAge: int((8 * time.Hour).Seconds())})
}
func (api *ControlAPI) clearCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: apiSessionCookie, Path: "/", HttpOnly: true, Secure: secureCookie(r), SameSite: http.SameSiteLaxMode, MaxAge: -1})
}
func secureCookie(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]), "https")
}
