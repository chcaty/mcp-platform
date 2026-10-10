package platform

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// --- WriteJSON -----------------------------------------------------------

func TestWriteJSONShape(t *testing.T) {
	recorder := httptest.NewRecorder()
	WriteJSON(recorder, http.StatusCreated, map[string]any{"ok": true, "count": 2})

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusCreated)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want %q", got, "application/json; charset=utf-8")
	}
	body := recorder.Body.String()
	if !strings.HasPrefix(body, `{"`) || !strings.HasSuffix(body, `}`) {
		t.Fatalf("body = %q, want a bare JSON object with no trailing newline", body)
	}
	if strings.HasSuffix(body, "\n") {
		t.Fatalf("body %q must not end with a newline", body)
	}
}

func TestWriteJSONNilBody(t *testing.T) {
	recorder := httptest.NewRecorder()
	WriteJSON(recorder, http.StatusOK, nil)
	if got := recorder.Body.String(); got != "null" {
		t.Fatalf("body = %q, want %q", got, "null")
	}
}

func TestWriteJSONUnencodableBody(t *testing.T) {
	recorder := httptest.NewRecorder()
	WriteJSON(recorder, http.StatusOK, map[string]any{"bad": make(chan int)})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (headers already sent)", recorder.Code, http.StatusOK)
	}
	if got := recorder.Body.String(); got != `{"error":"response encoding failed"}` {
		t.Fatalf("body = %q, want the encoding-failure fallback", got)
	}
}

func TestWriteJSONSemanticRoundTrip(t *testing.T) {
	// The response must decode back to the same value regardless of the
	// encoder's HTML-escaping choices.
	value := map[string]any{"markup": "<b>&</b>", "n": float64(1)}
	recorder := httptest.NewRecorder()
	WriteJSON(recorder, http.StatusOK, value)

	var decoded map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if decoded["markup"] != "<b>&</b>" || decoded["n"] != float64(1) {
		t.Fatalf("decoded = %#v, want round trip of %#v", decoded, value)
	}
}

// jsonBody builds a request around a JSON body, or an empty one when body is "".
func jsonBody(t *testing.T, body string, _ int) *http.Request {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	request.ContentLength = int64(len(body))
	return request
}

// --- DecodeJSON ----------------------------------------------------------

type decodeTarget struct {
	Name string `json:"name"`
}

func TestDecodeJSONIntoStruct(t *testing.T) {
	var target decodeTarget
	if err := DecodeJSON(jsonBody(t, `{"name":"svc"}`, 0), &target, 0); err != nil {
		t.Fatalf("DecodeJSON error = %v", err)
	}
	if target.Name != "svc" {
		t.Fatalf("target = %#v, want name svc", target)
	}
}

func TestDecodeJSONEmptyBodyKeepsTarget(t *testing.T) {
	target := decodeTarget{Name: "kept"}
	if err := DecodeJSON(jsonBody(t, "", 0), &target, 0); err != nil {
		t.Fatalf("DecodeJSON error = %v", err)
	}
	if target.Name != "kept" {
		t.Fatalf("target = %#v, want untouched target", target)
	}
}

func TestDecodeJSONErrors(t *testing.T) {
	if err := DecodeJSON(jsonBody(t, "{bad", 0), &decodeTarget{}, 0); !errors.Is(err, ErrInvalidJSON) {
		t.Fatalf("malformed error = %v, want ErrInvalidJSON", err)
	}
	request := jsonBody(t, `{"name":"x"}`, 0)
	request.Header.Set("Content-Length", "1048576")
	if err := DecodeJSON(request, &decodeTarget{}, 64); !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("oversized error = %v, want ErrBodyTooLarge", err)
	}
}

// --- JSONBodyLimit -------------------------------------------------------

func TestJSONBodyLimitResolution(t *testing.T) {
	t.Setenv("MAX_JSON_BODY_BYTES", "")
	if got := JSONBodyLimit(); got != DefaultJSONBodyLimit {
		t.Fatalf("unset limit = %d, want %d", got, DefaultJSONBodyLimit)
	}
	t.Setenv("MAX_JSON_BODY_BYTES", "2048")
	if got := JSONBodyLimit(); got != 2048 {
		t.Fatalf("configured limit = %d, want 2048", got)
	}
	for _, invalid := range []string{"0", "-5", "abc", " "} {
		t.Setenv("MAX_JSON_BODY_BYTES", invalid)
		if got := JSONBodyLimit(); got != DefaultJSONBodyLimit {
			t.Fatalf("limit for %q = %d, want fallback %d", invalid, got, DefaultJSONBodyLimit)
		}
	}
}

// --- token validation ----------------------------------------------------

func TestValidHeaderToken(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/api/x", nil)
	request.Header.Set("x-mcp-console-token", "secret")
	if !ValidHeaderToken(request, "x-mcp-console-token", "secret") {
		t.Fatal("matching token rejected")
	}
	if ValidHeaderToken(request, "x-mcp-console-token", "other") {
		t.Fatal("mismatched token accepted")
	}
	if ValidHeaderToken(request, "x-mcp-console-token", "") {
		t.Fatal("empty expected token accepted")
	}
	if ValidHeaderToken(request, "x-missing", "secret") {
		t.Fatal("missing header accepted")
	}
	if ValidHeaderToken(request, "x-mcp-console-token", "secret-longer") {
		t.Fatal("length-mismatched token accepted")
	}
}

func TestValidInternalToken(t *testing.T) {
	byHeader := httptest.NewRequest(http.MethodGet, "/internal/x", nil)
	byHeader.Header.Set("X-MCP-Platform-Token", "internal")
	if !ValidInternalToken(byHeader, "internal") {
		t.Fatal("header token rejected")
	}

	byBearer := httptest.NewRequest(http.MethodGet, "/internal/x", nil)
	byBearer.Header.Set("Authorization", "Bearer internal")
	if !ValidInternalToken(byBearer, "internal") {
		t.Fatal("bearer token rejected")
	}

	wrongScheme := httptest.NewRequest(http.MethodGet, "/internal/x", nil)
	wrongScheme.Header.Set("Authorization", "Basic internal")
	if ValidInternalToken(wrongScheme, "internal") {
		t.Fatal("non-bearer Authorization accepted")
	}

	if ValidInternalToken(httptest.NewRequest(http.MethodGet, "/internal/x", nil), "internal") {
		t.Fatal("missing credentials accepted")
	}
	if ValidInternalToken(byHeader, "") {
		t.Fatal("empty expected token accepted")
	}
	if ValidInternalToken(byHeader, "longer-internal") {
		t.Fatal("length-mismatched token accepted")
	}
}

// --- StringRecord --------------------------------------------------------

func TestStringRecordValidation(t *testing.T) {
	record, ok := StringRecord(map[string]any{"A": "1", "B": "2"})
	if !ok || record["A"] != "1" || record["B"] != "2" {
		t.Fatalf("record = %#v ok=%v, want both entries", record, ok)
	}
	if _, ok := StringRecord(map[string]any{"A": 1}); ok {
		t.Fatal("non-string value accepted")
	}
	if _, ok := StringRecord(map[string]any{"": "1"}); ok {
		t.Fatal("empty key accepted")
	}
	if _, ok := StringRecord([]any{"1"}); ok {
		t.Fatal("array accepted")
	}
	if _, ok := StringRecord(nil); ok {
		t.Fatal("nil accepted")
	}
}
