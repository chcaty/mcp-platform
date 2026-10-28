package adminapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/mcp-platform/manager/internal/accounts"
)

func (api *API) apiAuthStatus(w http.ResponseWriter, r *http.Request) {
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

func (api *API) apiAuthSetup(w http.ResponseWriter, r *http.Request) {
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
func (api *API) apiAuthLogin(w http.ResponseWriter, r *http.Request) {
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
func (api *API) apiAuthLogout(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodPost) {
		return
	}
	if c, e := r.Cookie(apiSessionCookie); e == nil && api.accounts != nil {
		_ = api.accounts.Logout(r.Context(), c.Value)
	}
	api.clearCookie(w, r)
	apiWriteJSON(w, 200, map[string]bool{"ok": true})
}
func (api *API) decodeAccountBody(w http.ResponseWriter, r *http.Request, target any) bool {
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

func (api *API) setCookie(w http.ResponseWriter, r *http.Request, t string) {
	http.SetCookie(w, &http.Cookie{Name: apiSessionCookie, Value: t, Path: "/", HttpOnly: true, Secure: secureCookie(r), SameSite: http.SameSiteLaxMode, MaxAge: int((8 * time.Hour).Seconds())})
}
func (api *API) clearCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: apiSessionCookie, Path: "/", HttpOnly: true, Secure: secureCookie(r), SameSite: http.SameSiteLaxMode, MaxAge: -1})
}
func secureCookie(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]), "https")
}
