package adminapi

import (
	"net/http"
)

// acquireLogin translates the account-domain admission decision into the
// Manager API's JSON error and retry hint.
func (api *API) acquireLogin(w http.ResponseWriter, r *http.Request, username string) (func(), bool) {
	release, ok := api.loginLimit.Acquire(r.RemoteAddr, username)
	if !ok {
		w.Header().Set("Retry-After", "60")
		apiError(w, http.StatusTooManyRequests, "Too many authentication attempts; retry later")
	}
	return release, ok
}
