package config

import (
	"strings"
	"testing"
)

// --- authentication configuration ------------------------------------------

// TestAuthConfigurationRefusesToStartUnusable pins the startup guard: a
// configuration that cannot authenticate anybody must stop the process instead
// of serving as if every caller were anonymous. The Node Gateway throws from
// createAuthenticator instead; the outcome — no MCP traffic — is the same.
func TestAuthConfigurationRefusesToStartUnusable(t *testing.T) {
	for _, testCase := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{
			name: "unknown auth mode",
			env:  map[string]string{"AUTH_MODE": "trusted"},
			want: "AUTH_MODE",
		},
		{
			name: "partial keycloak configuration",
			env:  map[string]string{"KEYCLOAK_ISSUER": "https://issuer"},
			want: "KEYCLOAK",
		},
		{
			name: "production without keycloak or dev auth",
			env:  map[string]string{"NODE_ENV": "production"},
			want: "production",
		},
		{
			name: "production with a loose dev auth value",
			env:  map[string]string{"NODE_ENV": "production", "DEV_AUTH": "1"},
			want: "production",
		},
		{
			name: "production with a quoted dev auth value",
			env:  map[string]string{"NODE_ENV": "production", "DEV_AUTH": `"true"`},
			want: "production",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			clearConfigEnv(t)
			for key, value := range testCase.env {
				t.Setenv(key, value)
			}
			_, err := Load()
			if err == nil {
				t.Fatalf("Load() accepted %v", testCase.env)
			}
			if !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("error = %v, want it to mention %q", err, testCase.want)
			}
		})
	}
}

func TestAuthConfigurationAccepted(t *testing.T) {
	keycloak := map[string]string{
		"KEYCLOAK_ISSUER":   "https://keycloak.test/realms/company",
		"KEYCLOAK_AUDIENCE": "mcp-platform",
		"KEYCLOAK_JWKS_URI": "https://keycloak.test/realms/company/protocol/openid-connect/certs",
	}

	t.Run("production keycloak", func(t *testing.T) {
		clearConfigEnv(t)
		for key, value := range keycloak {
			t.Setenv(key, value)
		}
		t.Setenv("NODE_ENV", "production")
		c, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if !c.Production || !c.IdentityOptions(nil, nil).Keycloak.Configured() {
			t.Fatalf("configuration = %+v", c)
		}
	})

	t.Run("production dev auth escape hatch", func(t *testing.T) {
		clearConfigEnv(t)
		t.Setenv("NODE_ENV", "production")
		t.Setenv("DEV_AUTH", "true")
		c, err := Load()
		if err != nil {
			t.Fatalf("DEV_AUTH=true must be accepted in production: %v", err)
		}
		if !c.DevAuth {
			t.Fatal("DevAuth = false")
		}
	})

	t.Run("trusted gateway needs no keycloak", func(t *testing.T) {
		clearConfigEnv(t)
		t.Setenv("NODE_ENV", "production")
		t.Setenv("AUTH_MODE", "trusted-gateway")
		if _, err := Load(); err != nil {
			t.Fatalf("Load: %v", err)
		}
	})

	t.Run("trusted gateway tolerates a stray keycloak coordinate", func(t *testing.T) {
		clearConfigEnv(t)
		t.Setenv("NODE_ENV", "production")
		t.Setenv("AUTH_MODE", "trusted-gateway")
		t.Setenv("KEYCLOAK_ISSUER", "https://keycloak.test/realms/company")
		// Only keycloak mode reads these, so one leftover variable must not
		// stop a deployment that delegates verification upstream.
		if _, err := Load(); err != nil {
			t.Fatalf("Load: %v", err)
		}
	})

	t.Run("intranet mode needs no keycloak", func(t *testing.T) {
		clearConfigEnv(t)
		t.Setenv("NODE_ENV", "production")
		t.Setenv("AUTH_MODE", "none")
		if _, err := Load(); err != nil {
			t.Fatalf("Load: %v", err)
		}
	})
}

// TestAuthModeIsRecorded pins that AUTH_MODE reaches the identity resolution
// instead of being ignored: AUTH_MODE=trusted-gateway used to fall through to
// "no verifier", which made every request carrying a bearer 401.
func TestAuthModeIsRecorded(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("AUTH_MODE", "trusted-gateway")
	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.AuthMode != "trusted-gateway" {
		t.Fatalf("AuthMode = %q", c.AuthMode)
	}
	options := c.IdentityOptions(nil, nil)
	if options.Mode != "trusted-gateway" || options.Production {
		t.Fatalf("identity options = %+v", options)
	}

	// The empty default is keycloak, and the intranet identity carries the
	// ANONYMOUS_* values.
	clearConfigEnv(t)
	t.Setenv("AUTH_MODE", "none")
	t.Setenv("ANONYMOUS_SUBJECT", "svc-intranet")
	t.Setenv("ANONYMOUS_ROLES", "mcp-admin, mcp-viewer")
	t.Setenv("ANONYMOUS_GROUPS", "ops")
	c, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	user := c.IntranetIdentity()
	if user.Subject != "svc-intranet" || user.Email != "svc-intranet@intranet" {
		t.Fatalf("intranet identity = %+v", user)
	}
	if strings.Join(user.Roles, "|") != "mcp-admin|mcp-viewer" {
		t.Fatalf("roles = %v", user.Roles)
	}
	if strings.Join(user.Groups, "|") != "ops" {
		t.Fatalf("groups = %v", user.Groups)
	}
}
