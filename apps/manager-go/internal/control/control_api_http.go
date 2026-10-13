package control

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/mcp-platform/manager/internal/platform"
)

// apiRecover turns a handler panic into the same 500 the TypeScript server's
// outer try/catch produces, so one broken subsystem cannot take the HTTP
// connection down with it.
func (api *ControlAPI) apiRecover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}
			if recovered == http.ErrAbortHandler {
				panic(recovered)
			}
			api.logger.Error("control API handler failed",
				"method", r.Method, "path", r.URL.Path, "error", fmt.Sprint(recovered))
			apiError(w, http.StatusInternalServerError, "Internal server error")
		}()
		next.ServeHTTP(w, r)
	})
}

// apiWriteJSON writes one JSON response exactly like the TypeScript `json`
// helper: the same content type, no HTML escaping and no trailing newline.
func apiWriteJSON(w http.ResponseWriter, status int, body any) {
	data, err := apiEncodeJSON(body)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"Failed to encode response"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// apiEncodeJSON renders a value the way JSON.stringify does; the encoder lives in
// platform so the internal control server answers the same bytes.
func apiEncodeJSON(body any) ([]byte, error) {
	return platform.EncodeJSON(body)
}

// apiError writes the `{"error": message}` shape every failing endpoint uses.
func apiError(w http.ResponseWriter, status int, message string) {
	apiWriteJSON(w, status, map[string]string{"error": message})
}

// apiMethodNotAllowed answers a known path used with an unsupported method: the
// same message and an Allow header as the Manager's other Go endpoints.
//
// This is a deliberate divergence from the TypeScript server, which answers 404
// `Not found` for any method it does not handle. 405 with an `Allow` header is
// what HTTP defines for exactly this case, and it lets a client (or a proxy)
// discover the supported methods instead of concluding the endpoint does not
// exist. Nothing in the platform depends on the old status: the Console is the
// only caller, and it sends the methods its own routes declare.
func apiMethodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	apiError(w, http.StatusMethodNotAllowed, "Method not allowed")
}

// methods guards a handler's supported methods, writing the 405 with its `Allow`
// header itself when the request's method is not one of them. It reports whether
// the caller should continue:
//
// if !api.methods(w, r, http.MethodGet, http.MethodPost) {
// return // wrong method; the response has already been written
// }
//
// This exists because Go's ServeMux cannot express both things this API needs at
// once. Built-in method patterns (`"GET /api/me"`) do answer 405, but they write
// the stdlib's plain-text body and derive their own `Allow` (always including
// HEAD), whereas this API answers JSON and publishes exactly the methods each
// route declares. A catch-all subtree pattern instead swallows a wrong method
// into a 404 with no `Allow` at all — the behavior the TypeScript server had and
// this rewrite deliberately changed (see the note above).
//
// Declaring the methods next to the route and guarding in one helper also means
// a new handler cannot forget the guard: the `Allow` list and the dispatch are
// written on the same line.
func (api *ControlAPI) methods(w http.ResponseWriter, r *http.Request, allowed ...string) bool {
	for _, method := range allowed {
		if r.Method == method {
			return true
		}
	}
	apiMethodNotAllowed(w, strings.Join(allowed, ", "))
	return false
}

// apiNotFound is the JSON 404 for an unknown `/api/...` path, matching the
// TypeScript server's fallback body.
func (api *ControlAPI) apiNotFound(w http.ResponseWriter, _ *http.Request) {
	apiError(w, http.StatusNotFound, "Not found")
}

// apiHealth reports liveness. The TypeScript answers `{status:"ok"}`; the
// configured version is added when the composition root supplies one.
func (api *ControlAPI) apiHealth(w http.ResponseWriter, _ *http.Request) {
	body := map[string]any{"status": "ok"}
	if api.version != "" {
		body["version"] = api.version
	}
	apiWriteJSON(w, http.StatusOK, body)
}
