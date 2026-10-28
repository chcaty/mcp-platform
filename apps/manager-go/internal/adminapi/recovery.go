package adminapi

import (
	"net/http"
	"strings"
)

// Keep state readable during runtime recovery, while preventing a stale
// startup route load from overwriting a management mutation made concurrently.
func (api *API) apiRecoveryGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if api.plane == nil || !api.plane.Restoring() || r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}
		_, pattern := api.route.Handler(r)
		if pattern == "/api" || pattern == "/api/" || pattern == "" || api.routeAccess[pattern] == apiPublic ||
			pattern == "/api/auth/logout" || strings.HasPrefix(pattern, "/api/playground/") || strings.HasPrefix(pattern, "/api/platform/tools/") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Retry-After", "1")
		apiError(w, http.StatusServiceUnavailable, "Manager runtime recovery is in progress")
	})
}
