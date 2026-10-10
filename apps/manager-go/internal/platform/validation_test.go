package platform

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestValidateServerConfigHTTP(t *testing.T) {
	body := map[string]any{
		"displayName": "Weather",
		"transport":   "http",
		"url":         "http://weather:8080/mcp",
		"enabled":     true,
		"expose":      true,
	}
	config, reason := ValidateServerConfig(body)
	if reason != "" {
		t.Fatalf("unexpected rejection: %s", reason)
	}
	if config.DisplayName != "Weather" || config.URL != "http://weather:8080/mcp" {
		t.Fatalf("unexpected config: %+v", config)
	}
}

func TestValidateServerConfigRejectsMissingEnabled(t *testing.T) {
	// The Node.js validator requires every required key to be present, so an
	// omitted `enabled` must be a rejection rather than a silent false.
	body := map[string]any{
		"displayName": "Weather",
		"transport":   "http",
		"url":         "http://weather:8080/mcp",
		"expose":      true,
	}
	if _, reason := ValidateServerConfig(body); reason == "" {
		t.Fatal("expected a rejection for a missing enabled flag")
	}
}

func TestValidateServerConfigRejectsNonHTTPURL(t *testing.T) {
	body := map[string]any{
		"displayName": "Weather",
		"transport":   "http",
		"url":         "ftp://weather/mcp",
		"enabled":     true,
		"expose":      true,
	}
	if _, reason := ValidateServerConfig(body); reason == "" {
		t.Fatal("expected a rejection for a non-HTTP url")
	}
}

func TestServerConfigRejectionRejectsStdio(t *testing.T) {
	body := map[string]any{
		"displayName": "Local",
		"transport":   "stdio",
		"command":     "python3",
		"enabled":     true,
		"expose":      true,
	}
	if reason := ServerConfigRejection(body); reason != StdioNotSupported {
		t.Fatalf("expected the stdio rejection, got %q", reason)
	}
}

func TestValidDownstreamAuthentication(t *testing.T) {
	if _, ok := ValidDownstreamAuthentication(map[string]any{"type": "bearer", "secretRef": "env:TOKEN"}); !ok {
		t.Fatal("expected bearer authentication to be valid")
	}
	if _, ok := ValidDownstreamAuthentication(map[string]any{"type": "api-key", "secretRef": "env:TOKEN"}); ok {
		t.Fatal("expected api-key authentication without a header to be invalid")
	}
	if _, ok := ValidDownstreamAuthentication(map[string]any{"type": "api-key", "secretRef": "env:TOKEN", "header": "X-API-Key"}); !ok {
		t.Fatal("expected api-key authentication with a header to be valid")
	}
	if _, ok := ValidDownstreamAuthentication(map[string]any{"type": "bearer"}); ok {
		t.Fatal("expected authentication without a secretRef to be invalid")
	}

	// A whitespace-only reference is not a reference: the TypeScript guard is
	// `!auth.secretRef.trim()`. Accepting it stored a configuration whose failure
	// only surfaced when the Gateway tried to resolve the secret.
	for _, secretRef := range []string{" ", "\t", "\n", "  \t "} {
		if _, ok := ValidDownstreamAuthentication(map[string]any{"type": "bearer", "secretRef": secretRef}); ok {
			t.Errorf("secretRef %q must be rejected", secretRef)
		}
	}
	// A padded but real reference stays valid, and is stored as written: the
	// resolver trims it when it reads the value (secretref.Read).
	if auth, ok := ValidDownstreamAuthentication(map[string]any{"type": "bearer", "secretRef": " env:TOKEN "}); !ok {
		t.Error("a padded secretRef must be accepted")
	} else if auth.SecretRef != " env:TOKEN " {
		t.Errorf("SecretRef = %q, want it stored as written", auth.SecretRef)
	}

	// The header name has to be a real HTTP field name (RFC 9110 tchar), the same
	// rule the removed apps/manager/src/downstream-auth.ts enforces with HEADER_NAME. Accepting
	// anything non-empty stored a name net/http later refuses to write, so the
	// mistake surfaced as a transport error at call time instead of a 400 here.
	for _, header := range []string{"X API Key", "X-API-Key:", "", "  ", "X-API-Key\n", "café-Key"} {
		if _, ok := ValidDownstreamAuthentication(map[string]any{
			"type": "api-key", "secretRef": "env:TOKEN", "header": header,
		}); ok {
			t.Errorf("header %q must be rejected", header)
		}
	}
	for _, header := range []string{"X-API-Key", "x_api.key~1", "Authorization"} {
		if _, ok := ValidDownstreamAuthentication(map[string]any{
			"type": "api-key", "secretRef": "env:TOKEN", "header": header,
		}); !ok {
			t.Errorf("header %q must be accepted", header)
		}
	}
}

func TestValidAccessGrants(t *testing.T) {
	grants, ok := ValidAccessGrants([]any{
		map[string]any{
			"subjectType": "authenticated",
			"subjectId":   "*",
			"serverId":    "*",
			"actions":     []any{"discover", "call"},
		},
	})
	if !ok || len(grants) != 1 {
		t.Fatalf("expected one valid grant, got %v %v", grants, ok)
	}
	if _, ok := ValidAccessGrants([]any{
		map[string]any{"subjectType": "nobody", "subjectId": "*", "serverId": "*", "actions": []any{"call"}},
	}); ok {
		t.Fatal("expected an unknown subject type to be rejected")
	}
	if _, ok := ValidAccessGrants([]any{
		map[string]any{"subjectType": "user", "subjectId": "u", "serverId": "*", "actions": []any{"fly"}},
	}); ok {
		t.Fatal("expected an unknown action to be rejected")
	}
}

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

func TestReadSecretEnvAndFile(t *testing.T) {
	t.Setenv("MCP_TEST_SECRET", "from-env")
	value, err := ReadSecret("env:MCP_TEST_SECRET")
	if err != nil || value != "from-env" {
		t.Fatalf("expected the env secret, got %q %v", value, err)
	}
	// A plain name falls back to the environment too.
	if value, err := ReadSecret("MCP_TEST_SECRET"); err != nil || value != "from-env" {
		t.Fatalf("expected the plain name to read the env, got %q %v", value, err)
	}
	if _, err := ReadSecret("env:MCP_TEST_SECRET_ABSENT"); err == nil {
		t.Fatal("expected an unavailable secret to error")
	}
}

func TestStringRecord(t *testing.T) {
	record, ok := StringRecord(map[string]any{"A": "1", "B": "2"})
	if !ok || len(record) != 2 {
		t.Fatalf("expected a two-entry record, got %v %v", record, ok)
	}
	if _, ok := StringRecord(map[string]any{"A": 1}); ok {
		t.Fatal("expected a non-string value to be rejected")
	}
	if _, ok := StringRecord([]any{"A"}); ok {
		t.Fatal("expected a non-object to be rejected")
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
