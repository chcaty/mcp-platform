package control

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/mcp-platform/manager/internal/platform"
)

// apiMaxJSONBodyBytesDefault mirrors the TypeScript readJson default
// (MAX_JSON_BODY_BYTES, 16 MiB).
const apiMaxJSONBodyBytesDefault = 16 * 1024 * 1024

// apiBodyError is a request-body failure carrying the status the TypeScript
// server layer answers with (413 for an oversized body, 400 for invalid JSON).
type apiBodyError struct {
	status  int
	message string
}

// Error implements error.
func (e *apiBodyError) Error() string { return e.message }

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

// apiMaxJSONBodyBytes resolves the accepted body size.
func apiMaxJSONBodyBytes() int {
	raw := strings.TrimSpace(os.Getenv("MAX_JSON_BODY_BYTES"))
	if raw == "" {
		return apiMaxJSONBodyBytesDefault
	}
	configured, err := strconv.Atoi(raw)
	if err != nil || configured <= 0 {
		return apiMaxJSONBodyBytesDefault
	}
	return configured
}

// apiReadBody decodes a JSON request body the way the TypeScript readJson does:
// an empty body is `{}`, JSON `null` stays null, an oversized body is a 413 and
// malformed JSON is a 400.
//
// It does not reuse platform.DecodeJSON, which serves the internal control
// plane: the Console-facing contract here is the TypeScript one — 400/413 with
// these exact messages, an empty body decoding to `{}` rather than to the zero
// value — and those bytes are asserted by the Console tests, so the two readers
// cannot be merged without giving one of them the other's error policy.
func (api *ControlAPI) apiReadBody(r *http.Request) (any, error) {
	limit := apiMaxJSONBodyBytes()
	if raw := strings.TrimSpace(r.Header.Get("Content-Length")); raw != "" {
		if length, err := strconv.ParseInt(raw, 10, 64); err == nil && length > int64(limit) {
			return nil, &apiBodyError{status: http.StatusRequestEntityTooLarge, message: apiBodyTooLargeMessage(limit)}
		}
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, int64(limit)+1))
	if err != nil {
		return nil, &apiBodyError{status: http.StatusBadRequest, message: "Request body must be valid JSON"}
	}
	if len(data) > limit {
		return nil, &apiBodyError{status: http.StatusRequestEntityTooLarge, message: apiBodyTooLargeMessage(limit)}
	}
	if len(data) == 0 {
		return map[string]any{}, nil
	}
	var body any
	if err := json.Unmarshal(data, &body); err != nil {
		return nil, &apiBodyError{status: http.StatusBadRequest, message: "Request body must be valid JSON"}
	}
	return body, nil
}

// apiBodyTooLargeMessage mirrors the TypeScript message.
func apiBodyTooLargeMessage(limit int) string {
	return "JSON request body exceeds " + strconv.Itoa(limit) + " bytes"
}

// apiReadBodyOrFail reads the body, answering the request itself on failure.
func (api *ControlAPI) apiReadBodyOrFail(w http.ResponseWriter, r *http.Request) (any, bool) {
	body, err := api.apiReadBody(r)
	if err == nil {
		return body, true
	}
	var bodyErr *apiBodyError
	if errors.As(err, &bodyErr) {
		apiError(w, bodyErr.status, bodyErr.message)
		return nil, false
	}
	apiError(w, http.StatusBadRequest, err.Error())
	return nil, false
}

// apiObjectBody narrows a decoded body to a JSON object. A body that is not an
// object yields nil, so every field lookup reads as "absent" and the caller's
// required-field check rejects it, exactly like the TypeScript property access.
func apiObjectBody(value any) map[string]any {
	object, _ := value.(map[string]any)
	return object
}

// apiStringField reads a required string member.
func apiStringField(body map[string]any, name string) (string, bool) {
	value, ok := body[name].(string)
	return value, ok
}

// apiQueryInt parses an integer query parameter, falling back when it is absent
// or not a number (mirroring `Number(param ?? fallback)` with the invalid case
// folded onto the fallback).
func apiQueryInt(values url.Values, name string, fallback int) int {
	raw := strings.TrimSpace(values.Get(name))
	if raw == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return parsed
}

// apiQueryBool parses a boolean query parameter, falling back when it is absent
// or not a boolean literal. A destructive flag such as `purgeStorage` must never
// turn on for a value the operator did not mean, so anything unparseable keeps
// the safe fallback.
func apiQueryBool(values url.Values, name string, fallback bool) bool {
	raw := strings.TrimSpace(values.Get(name))
	if raw == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(raw)
	if err != nil {
		return fallback
	}
	return parsed
}

// apiQueryLines parses the `lines` parameter, clamps it to [1, max] and falls
// back when it is absent. A max of 0 means "no upper bound".
func apiQueryLines(values url.Values, name string, fallback, max int) int {
	lines := apiQueryInt(values, name, fallback)
	if lines < 1 {
		lines = 1
	}
	if max > 0 && lines > max {
		lines = max
	}
	return lines
}

// apiQueryOffset parses the `offset` parameter, which the log endpoints use to
// request a slice instead of the tail.
func apiQueryOffset(values url.Values) (int, bool) {
	raw, present := values["offset"]
	if !present || len(raw) == 0 {
		return 0, false
	}
	offset, err := strconv.Atoi(strings.TrimSpace(raw[0]))
	if err != nil || offset < 0 {
		return 0, true
	}
	return offset, true
}

// apiRequestID returns the caller's request id, generating one when absent.
func apiRequestID(r *http.Request) string {
	if value := strings.TrimSpace(r.Header.Get("X-Request-ID")); value != "" {
		return value
	}
	return uuid.NewString()
}

// apiSimulatedUserCredential returns the explicit Playground identity. It
// intentionally reads only the dedicated header and never the Manager session
// cookie or the ordinary Authorization header.
func apiSimulatedUserCredential(r *http.Request) SimulatedUserCredential {
	return SimulatedUserCredential{Authorization: r.Header.Get("x-mcp-playground-authorization")}
}

// apiPositiveNumber reports whether a decoded JSON number is a finite positive
// value, matching `typeof value === "number" && Number.isFinite(value) && value > 0`.
func apiPositiveNumber(value any) (float64, bool) {
	number, ok := value.(float64)
	if !ok || math.IsNaN(number) || math.IsInf(number, 0) || number <= 0 {
		return 0, false
	}
	return number, true
}
