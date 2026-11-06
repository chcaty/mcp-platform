package platform

import (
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

func TestValidateServerConfigRejectsStdio(t *testing.T) {
	body := map[string]any{
		"displayName": "Local",
		"transport":   "stdio",
		"command":     "python3",
		"enabled":     true,
		"expose":      true,
	}
	if _, reason := ValidateServerConfig(body); reason != StdioNotSupported {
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
