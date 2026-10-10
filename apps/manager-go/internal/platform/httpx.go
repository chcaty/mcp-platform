package platform

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
)

// ErrInvalidJSON is returned when a request body is not valid JSON.
var ErrInvalidJSON = errors.New("Request body must be valid JSON")

// ErrBodyTooLarge is returned when a request body exceeds the configured limit.
var ErrBodyTooLarge = errors.New("JSON request body exceeds the configured limit")

// DefaultJSONBodyLimit mirrors MAX_JSON_BODY_BYTES (16 MiB).
const DefaultJSONBodyLimit = 16 * 1024 * 1024

// JSONBodyLimit reads MAX_JSON_BODY_BYTES.
func JSONBodyLimit() int64 {
	raw := os.Getenv("MAX_JSON_BODY_BYTES")
	if raw == "" {
		return DefaultJSONBodyLimit
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return DefaultJSONBodyLimit
	}
	return n
}

// EncodeJSON renders a response body the way `JSON.stringify` does: no HTML
// escaping and no trailing newline.
//
// The Console parses these bodies, and its fixtures were recorded against the
// TypeScript server's bytes, so `<`, `>`, `&` stay literal instead of becoming
// `\u003c`, `\u003e`, `\u0026`. encoding/json still escapes U+2028/U+2029
// unconditionally, which no JSON parser distinguishes from the literal
// character; the checksum contract has its own canonicaliser for byte equality.
//
// Everything that answers JSON goes through here, so one process cannot answer
// two different byte encodings for the same value.
func EncodeJSON(body any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(body); err != nil {
		return nil, err
	}
	return []byte(strings.TrimSuffix(buffer.String(), "\n")), nil
}

// WriteJSON writes a JSON response with the same content type and encoding the
// Node.js Manager used. Mirrors `json()` in the removed
// apps/manager/src/http-utils.ts.
func WriteJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if body == nil {
		_, _ = w.Write([]byte("null"))
		return
	}
	encoded, err := EncodeJSON(body)
	if err != nil {
		_, _ = w.Write([]byte(`{"error":"response encoding failed"}`))
		return
	}
	_, _ = w.Write(encoded)
}

// DecodeJSON reads and decodes a JSON request body into v.
func DecodeJSON(r *http.Request, v any, limit int64) error {
	if limit <= 0 {
		limit = DefaultJSONBodyLimit
	}
	if raw := r.Header.Get("Content-Length"); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > limit {
			return fmt.Errorf("%w: %d bytes", ErrBodyTooLarge, limit)
		}
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > limit {
		return fmt.Errorf("%w: %d bytes", ErrBodyTooLarge, limit)
	}
	if len(data) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, v); err != nil {
		return ErrInvalidJSON
	}
	return nil
}

// ValidHeaderToken performs a constant-time comparison of an opaque credential
// carried by one header. Mirrors `validHeaderToken` in server-validation.ts.
func ValidHeaderToken(r *http.Request, headerName, expected string) bool {
	if expected == "" {
		return false
	}
	supplied := r.Header.Get(headerName)
	if supplied == "" {
		return false
	}
	return constantTimeEqual(supplied, expected)
}

// ValidInternalToken accepts the internal service token from either
// `X-MCP-Platform-Token` or `Authorization: Bearer <token>`.
// Mirrors `validInternalToken` in server-validation.ts.
func ValidInternalToken(r *http.Request, expected string) bool {
	if expected == "" {
		return false
	}
	supplied := r.Header.Get("X-MCP-Platform-Token")
	if supplied == "" {
		if auth := r.Header.Get("Authorization"); len(auth) > 7 && auth[:7] == "Bearer " {
			supplied = auth[7:]
		}
	}
	if supplied == "" {
		return false
	}
	return constantTimeEqual(supplied, expected)
}

func constantTimeEqual(left, right string) bool {
	if len(left) != len(right) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(left), []byte(right)) == 1
}

// StringRecord reports whether v is a JSON object with non-empty string keys
// and string values.
func StringRecord(v any) (map[string]string, bool) {
	raw, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	result := make(map[string]string, len(raw))
	for key, item := range raw {
		if key == "" {
			return nil, false
		}
		str, ok := item.(string)
		if !ok {
			return nil, false
		}
		result[key] = str
	}
	return result, true
}
