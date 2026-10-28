package adminapi

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/mcp-platform/manager/internal/mcp/playground"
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
func (api *API) apiReadBody(r *http.Request) (any, error) {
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
func (api *API) apiReadBodyOrFail(w http.ResponseWriter, r *http.Request) (any, bool) {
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
func apiSimulatedUserCredential(r *http.Request) playground.Credential {
	return playground.Credential{Authorization: r.Header.Get("x-mcp-playground-authorization")}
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
