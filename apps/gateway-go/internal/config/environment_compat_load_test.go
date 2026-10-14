package config

import (
	"testing"
	"time"

	"github.com/mcp-platform/contracts/identity"
)

// TestRenamedEnvironmentVariablesAreRead pins the variable names the deployment
// templates actually set. Go read different ones, so the values were silently
// ignored and the limits stayed at their defaults.
func TestRenamedEnvironmentVariablesAreRead(t *testing.T) {
	t.Run("rate limit max", func(t *testing.T) {
		clearConfigEnv(t)
		// compose.yaml and the Helm chart set GATEWAY_RATE_LIMIT_MAX.
		t.Setenv("GATEWAY_RATE_LIMIT_MAX", "42")
		c, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if c.RateLimitMaxReqs != 42 {
			t.Fatalf("RateLimitMaxReqs = %d, want 42 from GATEWAY_RATE_LIMIT_MAX", c.RateLimitMaxReqs)
		}

		// The former Go-only name still works, so an existing local environment
		// is not silently reset.
		clearConfigEnv(t)
		t.Setenv("GATEWAY_RATE_LIMIT_MAX_REQUESTS", "7")
		c, err = Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if c.RateLimitMaxReqs != 7 {
			t.Fatalf("RateLimitMaxReqs = %d, want 7", c.RateLimitMaxReqs)
		}

		// The documented name wins when both are set.
		clearConfigEnv(t)
		t.Setenv("GATEWAY_RATE_LIMIT_MAX", "42")
		t.Setenv("GATEWAY_RATE_LIMIT_MAX_REQUESTS", "7")
		c, err = Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if c.RateLimitMaxReqs != 42 {
			t.Fatalf("RateLimitMaxReqs = %d, want 42", c.RateLimitMaxReqs)
		}
	})

	t.Run("rate limit enabled defaults on and only false disables it", func(t *testing.T) {
		for value, want := range map[string]bool{"": true, "true": true, "1": true, "false": false, "0": false} {
			clearConfigEnv(t)
			if value != "" {
				t.Setenv("GATEWAY_RATE_LIMIT_ENABLED", value)
			}
			c, err := Load()
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if c.RateLimitEnabled != want {
				t.Errorf("GATEWAY_RATE_LIMIT_ENABLED=%q: enabled = %v, want %v", value, c.RateLimitEnabled, want)
			}
		}
	})

	t.Run("admission per-replica ceiling", func(t *testing.T) {
		clearConfigEnv(t)
		t.Setenv("GATEWAY_ADMISSION_MAX_INFLIGHT_PER_REPLICA", "12")
		c, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if c.AdmissionMaxInFlight != 12 {
			t.Fatalf("AdmissionMaxInFlight = %d, want 12", c.AdmissionMaxInFlight)
		}
	})

	t.Run("admission retry-after", func(t *testing.T) {
		clearConfigEnv(t)
		t.Setenv("GATEWAY_ADMISSION_RETRY_AFTER_MS", "2500")
		c, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if c.AdmissionRetryAfterMs != 2500 {
			t.Fatalf("AdmissionRetryAfterMs = %d, want 2500", c.AdmissionRetryAfterMs)
		}
	})

	t.Run("downstream connect timeout", func(t *testing.T) {
		clearConfigEnv(t)
		t.Setenv("MCP_CONNECT_TIMEOUT_MS", "2500")
		c, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if c.ConnectTimeout != 2500*time.Millisecond {
			t.Fatalf("ConnectTimeout = %v, want 2.5s", c.ConnectTimeout)
		}
	})

	t.Run("downstream request timeout", func(t *testing.T) {
		clearConfigEnv(t)
		t.Setenv("MCP_REQUEST_TIMEOUT_MS", "300000")
		c, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if c.RequestTimeout != 5*time.Minute {
			t.Fatalf("RequestTimeout = %v, want 5m", c.RequestTimeout)
		}
	})

	// "0" must not read as "no bound", and garbage must not read as a zero
	// duration: both keep the 60s default, which the registry option then
	// enforces again by ignoring non-positive values.
	t.Run("downstream request timeout falls back to the default", func(t *testing.T) {
		for _, value := range []string{"0", "-1", "abc"} {
			clearConfigEnv(t)
			t.Setenv("MCP_REQUEST_TIMEOUT_MS", value)
			c, err := Load()
			if err != nil {
				t.Fatalf("Load(MCP_REQUEST_TIMEOUT_MS=%q): %v", value, err)
			}
			if c.RequestTimeout != 60*time.Second {
				t.Fatalf("RequestTimeout(MCP_REQUEST_TIMEOUT_MS=%q) = %v, want 60s", value, c.RequestTimeout)
			}
		}
	})
}

// TestFastDBDepartmentEnvironmentIsRead pins §3.1 of the roadmap: none of the six
// GATEWAY_FASTDB_*/cache variables used to be read at all, so department identity
// was never injected into a downstream call.
func TestFastDBDepartmentEnvironmentIsRead(t *testing.T) {
	t.Setenv("GATEWAY_FASTDB_SERVICE_URL", "https://fastdb.internal/")
	t.Setenv("GATEWAY_FASTDB_ACCESS_TOKEN", "token")
	t.Setenv("GATEWAY_FASTDB_DATABASE", "platform")
	t.Setenv("GATEWAY_FASTDB_REQUEST_TIMEOUT_MS", "2500")
	t.Setenv("GATEWAY_FASTDB_ALLOW_INSECURE_HTTP", "true")
	t.Setenv("GATEWAY_DEPARTMENT_CACHE_TTL_MS", "60000")

	config, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	options := config.DepartmentOptions()
	if options.ServiceURL != "https://fastdb.internal/" || options.Database != "platform" {
		t.Errorf("options = %+v, want the configured coordinates", options)
	}
	if options.RequestTimeoutMS != "2500" || options.CacheTTLMS != "60000" {
		t.Errorf("options = %+v, want the configured durations", options)
	}
	if options.AllowInsecureHTTP != "true" {
		t.Errorf("AllowInsecureHTTP = %q, want true", options.AllowInsecureHTTP)
	}

	// The resolver itself is built from those values, together with the mapping
	// the snapshot supplies.
	resolver, err := identity.FastDBDepartmentResolverFromEnv(options, identity.DefaultClaimMapping(), nil)
	if err != nil {
		t.Fatalf("FastDBDepartmentResolverFromEnv: %v", err)
	}
	if resolver == nil {
		t.Fatal("a fully configured FastDB environment must build a resolver")
	}

	// A partial set must fail at boot rather than silently disable mapping.
	partial := config.DepartmentOptions()
	partial.Database = ""
	if _, err := identity.FastDBDepartmentResolverFromEnv(partial, identity.DefaultClaimMapping(), nil); err == nil {
		t.Fatal("a partial FastDB configuration must be refused")
	}
}
