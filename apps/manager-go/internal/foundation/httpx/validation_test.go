package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestValidHeaderTokenIsConstantTimeAndExact(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/api/servers", nil)
	request.Header.Set("X-MCP-Console-Token", "secret-token")
	if !ValidHeaderToken(request, "X-MCP-Console-Token", "secret-token") {
		t.Fatal("expected the matching token to validate")
	}
	if ValidHeaderToken(request, "X-MCP-Console-Token", "secret-toke") {
		t.Fatal("expected a shorter token to be rejected")
	}
	if ValidHeaderToken(request, "X-MCP-Console-Token", "") {
		t.Fatal("expected an unconfigured token to reject everything")
	}
}

func TestValidInternalTokenAcceptsBothHeaders(t *testing.T) {
	byHeader := httptest.NewRequest(http.MethodGet, "/internal/snapshot", nil)
	byHeader.Header.Set("X-MCP-Platform-Token", "internal")
	if !ValidInternalToken(byHeader, "internal") {
		t.Fatal("expected the platform token header to validate")
	}
	byBearer := httptest.NewRequest(http.MethodGet, "/internal/snapshot", nil)
	byBearer.Header.Set("Authorization", "Bearer internal")
	if !ValidInternalToken(byBearer, "internal") {
		t.Fatal("expected the bearer token to validate")
	}
	if ValidInternalToken(httptest.NewRequest(http.MethodGet, "/internal/snapshot", nil), "internal") {
		t.Fatal("expected a missing credential to be rejected")
	}
}

func TestJSONBodyLimit(t *testing.T) {
	t.Setenv("MAX_JSON_BODY_BYTES", "1024")
	if got := JSONBodyLimit(); got != 1024 {
		t.Fatalf("expected 1024, got %d", got)
	}
	t.Setenv("MAX_JSON_BODY_BYTES", "not-a-number")
	if got := JSONBodyLimit(); got != DefaultJSONBodyLimit {
		t.Fatalf("expected the default, got %d", got)
	}
}

func TestDecodeJSONRejectsOversizedBody(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/servers", strings.NewReader(`{"a":"`+strings.Repeat("x", 64)+`"}`))
	var target map[string]any
	if err := DecodeJSON(request, &target, 8); err == nil {
		t.Fatal("expected an oversized body to be rejected")
	}
}

func TestDecodeJSONEmptyBodyIsAccepted(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/servers", strings.NewReader(""))
	var target map[string]any
	if err := DecodeJSON(request, &target, 1024); err != nil {
		t.Fatalf("expected an empty body to decode, got %v", err)
	}
}

func TestDecodeJSONRejectsInvalidJSON(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/servers", strings.NewReader("{not json"))
	var target map[string]any
	if err := DecodeJSON(request, &target, 1024); err != ErrInvalidJSON {
		t.Fatalf("expected ErrInvalidJSON, got %v", err)
	}
}
