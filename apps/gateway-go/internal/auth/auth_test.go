package auth

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

// --- GoodCrew --------------------------------------------------------------

func TestGoodCrewTokenFromMCPBody(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		body    string
		want    string
		wantErr bool
	}{
		{name: "single message", body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"_meta":{"token":"t1"}}}`, want: "t1"},
		{name: "trimmed", body: `{"params":{"_meta":{"token":"  t1  "}}}`, want: "t1"},
		{name: "batch agrees", body: `[{"params":{"_meta":{"token":"t2"}}},{"params":{"_meta":{"token":"t2"}}}]`, want: "t2"},
		{name: "batch conflicts", body: `[{"params":{"_meta":{"token":"t2"}}},{"params":{"_meta":{"token":"t3"}}}]`, wantErr: true},
		{name: "no meta", body: `{"params":{"name":"x"}}`},
		{name: "no params", body: `{"jsonrpc":"2.0","id":1}`},
		{name: "empty token", body: `{"params":{"_meta":{"token":""}}}`},
		{name: "blank token", body: `{"params":{"_meta":{"token":"   "}}}`},
		{name: "invalid json", body: `{not json`},
		{name: "empty body", body: ``},
		{name: "batch with empty token only", body: `[{"params":{"_meta":{"token":""}}}]`},
		{name: "scalar document", body: `5`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := GoodCrewTokenFromMCPBody([]byte(tc.body))
			if tc.wantErr {
				if !errors.Is(err, ErrConflictingGoodCrewTokens) {
					t.Fatalf("error = %v, want ErrConflictingGoodCrewTokens", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("GoodCrewTokenFromMCPBody: %v", err)
			}
			if got != tc.want {
				t.Fatalf("GoodCrewTokenFromMCPBody = %q, want %q", got, tc.want)
			}
		})
	}
}

// --- downstream headers ----------------------------------------------------

// TestDownstreamHeadersResolvesSecretRefs covers the downstream credential
// resolution contract: DownstreamHeaders resolves `authentication.secretRef`
// (env:/file:/secret:/plain), NOT a "token" field — DownstreamAuthentication is
// the {type, secretRef, header?} wire shape (packages/go-contracts/manager_config.go).
func TestDownstreamHeadersResolvesSecretRefs(t *testing.T) {
	// No t.Parallel: t.Setenv forbids it.
	t.Setenv("TEST_DOWNSTREAM_TOKEN", "env-secret-value")

	dir := t.TempDir()
	filePath := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(filePath, []byte("file-secret-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("bearer via env secretRef", func(t *testing.T) {
		headers, err := DownstreamHeaders(contracts.RouteServerEntry{
			Authentication: &contracts.DownstreamAuthentication{
				Type: "bearer", SecretRef: "env:TEST_DOWNSTREAM_TOKEN",
			},
		})
		if err != nil {
			t.Fatalf("DownstreamHeaders: %v", err)
		}
		if headers["Authorization"] != "Bearer env-secret-value" {
			t.Fatalf("Authorization = %q", headers["Authorization"])
		}
	})

	t.Run("api-key via file secretRef", func(t *testing.T) {
		headers, err := DownstreamHeaders(contracts.RouteServerEntry{
			Authentication: &contracts.DownstreamAuthentication{
				Type: "api-key", SecretRef: "file:" + filePath, Header: "X-API-Key",
			},
		})
		if err != nil {
			t.Fatalf("DownstreamHeaders: %v", err)
		}
		// Trailing newline is trimmed from the file content.
		if headers["X-API-Key"] != "file-secret-value" {
			t.Fatalf("X-API-Key = %q", headers["X-API-Key"])
		}
	})

	// `secret:` is a header-value prefix, not a reference form: readSecret rejects
	// it, and a secretRef that resolves to nothing must fail rather than be sent
	// downstream as the literal string. The Gateway used to do the latter, which
	// made a correctly configured route authenticate with the wrong value.
	t.Run("secret prefix in a secretRef is not resolved", func(t *testing.T) {
		_, err := DownstreamHeaders(contracts.RouteServerEntry{
			Authentication: &contracts.DownstreamAuthentication{
				Type: "bearer", SecretRef: "secret:  literal-secret  ",
			},
		})
		if err == nil {
			t.Fatal("a secret: reference must not be used as a literal credential")
		}
	})

	t.Run("a bare name resolves from the environment", func(t *testing.T) {
		t.Setenv("PLAIN_SECRET_NAME", "from-env")
		headers, err := DownstreamHeaders(contracts.RouteServerEntry{
			Authentication: &contracts.DownstreamAuthentication{
				Type: "bearer", SecretRef: "PLAIN_SECRET_NAME",
			},
		})
		if err != nil {
			t.Fatalf("DownstreamHeaders: %v", err)
		}
		if headers["Authorization"] != "Bearer from-env" {
			t.Fatalf("Authorization = %q", headers["Authorization"])
		}
	})

	t.Run("a bare name that names nothing is an error", func(t *testing.T) {
		_, err := DownstreamHeaders(contracts.RouteServerEntry{
			Authentication: &contracts.DownstreamAuthentication{
				Type: "bearer", SecretRef: "absent-secret-name",
			},
		})
		if err == nil || !strings.Contains(err.Error(), "Secret is unavailable") {
			t.Fatalf("error = %v, want the reference to be refused", err)
		}
	})

	t.Run("default type uses header or Authorization", func(t *testing.T) {
		t.Setenv("GATEWAY_CUSTOM_SECRET", "custom-secret")
		headers, err := DownstreamHeaders(contracts.RouteServerEntry{
			Authentication: &contracts.DownstreamAuthentication{
				Type: "custom", SecretRef: "env:GATEWAY_CUSTOM_SECRET",
			},
		})
		if err != nil {
			t.Fatalf("DownstreamHeaders: %v", err)
		}
		if headers["Authorization"] != "custom-secret" {
			t.Fatalf("Authorization = %q", headers["Authorization"])
		}
		headers, err = DownstreamHeaders(contracts.RouteServerEntry{
			Authentication: &contracts.DownstreamAuthentication{
				Type: "custom", SecretRef: "env:GATEWAY_CUSTOM_SECRET", Header: "X-Custom",
			},
		})
		if err != nil {
			t.Fatalf("DownstreamHeaders: %v", err)
		}
		if headers["X-Custom"] != "custom-secret" {
			t.Fatalf("X-Custom = %q", headers["X-Custom"])
		}
	})

	t.Run("api-key without header is an error", func(t *testing.T) {
		_, err := DownstreamHeaders(contracts.RouteServerEntry{
			Authentication: &contracts.DownstreamAuthentication{
				Type: "api-key", SecretRef: "env:TEST_DOWNSTREAM_TOKEN",
			},
		})
		if err == nil || !strings.Contains(err.Error(), "requires a header") {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("missing env var is an error", func(t *testing.T) {
		_, err := DownstreamHeaders(contracts.RouteServerEntry{
			Authentication: &contracts.DownstreamAuthentication{
				Type: "bearer", SecretRef: "env:TEST_DOWNSTREAM_ABSENT",
			},
		})
		if err == nil || !strings.Contains(err.Error(), "TEST_DOWNSTREAM_ABSENT") {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("missing secret file is an error", func(t *testing.T) {
		_, err := DownstreamHeaders(contracts.RouteServerEntry{
			Authentication: &contracts.DownstreamAuthentication{
				Type: "bearer", SecretRef: "file:/nonexistent/secret",
			},
		})
		if err == nil || !strings.Contains(err.Error(), "Secret is unavailable") {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestDownstreamHeadersPlainHeaders(t *testing.T) {
	// No t.Parallel: t.Setenv forbids it.
	t.Setenv("TEST_DOWNSTREAM_HEADER", "from-env")

	headers, err := DownstreamHeaders(contracts.RouteServerEntry{
		Headers: map[string]string{
			"X-Static": "static-value",
			// No `secret:` prefix, so this is a literal header value — the Node
			// Gateway uses it verbatim (downstream-auth.ts), it does not resolve it.
			"X-FromEnv": "env:TEST_DOWNSTREAM_HEADER",
		},
	})
	if err != nil {
		t.Fatalf("DownstreamHeaders: %v", err)
	}
	if headers["X-Static"] != "static-value" {
		t.Fatalf("X-Static = %q", headers["X-Static"])
	}
	if headers["X-FromEnv"] != "env:TEST_DOWNSTREAM_HEADER" {
		t.Fatalf("X-FromEnv = %q, want the verbatim value", headers["X-FromEnv"])
	}

	// A failing `secret:` reference fails the whole call.
	if _, err := DownstreamHeaders(contracts.RouteServerEntry{
		Headers: map[string]string{"X-Bad": "secret:env:TEST_DOWNSTREAM_ABSENT"},
	}); err == nil {
		t.Fatal("missing header secret must error")
	}

	// Nothing configured -> nil headers, no error.
	got, err := DownstreamHeaders(contracts.RouteServerEntry{})
	if err != nil || got != nil {
		t.Fatalf("empty config = %v, %v; want nil, nil", got, err)
	}
}

// TestPinnedAuthenticationUsesSecretRefNotToken pins the wire shape: there is no
// `token` field to resolve, the single source of truth is
// {type, secretRef, header?} (packages/go-contracts/manager_config.go).
func TestPinnedAuthenticationUsesSecretRefNotToken(t *testing.T) {
	t.Parallel()
	auth := &contracts.DownstreamAuthentication{Type: "bearer", SecretRef: "my-ref"}
	if auth.SecretRef != "my-ref" {
		t.Fatal("SecretRef not set")
	}
	// The wire shape carries no token: a `{type, header, token}` document must
	// not smuggle one through the typed struct.
	raw, err := json.Marshal(auth)
	if err != nil {
		t.Fatalf("marshal authentication: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal authentication: %v", err)
	}
	if _, present := decoded["token"]; present {
		t.Errorf("serialised authentication carries a token field: %s", raw)
	}
	if decoded["secretRef"] != "my-ref" {
		t.Errorf("serialised authentication = %s, want secretRef", raw)
	}
}

// TestDownstreamHeadersOnlyResolvesSecretPrefixedHeaderValues pins the other half
// of the TypeScript contract (the removed apps/gateway/src/downstream-auth.ts): a static
// header value is used verbatim, and only a `secret:`-prefixed one is resolved.
//
// The Gateway used to resolve every header value, so a header whose literal value
// happened to look like a reference was rewritten — and a plain name that named
// nothing was sent as the credential itself.
func TestDownstreamHeadersOnlyResolvesSecretPrefixedHeaderValues(t *testing.T) {
	t.Setenv("DOWNSTREAM_HEADER_SECRET", "resolved-value")

	headers, err := DownstreamHeaders(contracts.RouteServerEntry{
		Headers: map[string]string{
			"X-Literal": "env:DOWNSTREAM_HEADER_SECRET",
			"X-Secret":  "secret:env:DOWNSTREAM_HEADER_SECRET",
			"X-Plain":   "plain-value",
		},
	})
	if err != nil {
		t.Fatalf("DownstreamHeaders: %v", err)
	}
	if headers["X-Literal"] != "env:DOWNSTREAM_HEADER_SECRET" {
		t.Errorf("X-Literal = %q, want the verbatim value", headers["X-Literal"])
	}
	if headers["X-Secret"] != "resolved-value" {
		t.Errorf("X-Secret = %q, want the resolved secret", headers["X-Secret"])
	}
	if headers["X-Plain"] != "plain-value" {
		t.Errorf("X-Plain = %q, want the verbatim value", headers["X-Plain"])
	}

	if _, err := DownstreamHeaders(contracts.RouteServerEntry{
		Headers: map[string]string{"X-Missing": "secret:absent-secret-name"},
	}); err == nil {
		t.Error("a secret: header whose target is missing must fail, not send the reference text")
	}
}
