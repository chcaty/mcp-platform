package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts/identity"
)

// clearConfigEnv scrubs every variable Load reads so ambient CI/developer
// values cannot leak into a test.
func clearConfigEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"GATEWAY_PORT", "GATEWAY_CONTROL_ADDRESS", "GATEWAY_POLL_INTERVAL_MS",
		"GATEWAY_LKG_PATH", "GATEWAY_AUDIT_PATH", "GATEWAY_DATABASE_URL", "DATABASE_URL",
		"KEYCLOAK_ISSUER", "KEYCLOAK_AUDIENCE", "KEYCLOAK_JWKS_URI", "DEV_AUTH",
		"GATEWAY_PUBLIC_BASE_URL", "GATEWAY_DOWNLOAD_SECRET", "GATEWAY_DOWNLOAD_SECRET_PREVIOUS",
		"GATEWAY_TASK_SECRET", "GATEWAY_TASK_SECRET_PREVIOUS", "INTERNAL_SERVICE_TOKEN",
		"GATEWAY_TASK_STORE_ENABLED", "GATEWAY_TASK_TTL_MS", "GATEWAY_TASK_ORPHAN_GRACE_MS",
		"GATEWAY_ADMISSION_MODE", "GATEWAY_ADMISSION_MAX_IN_FLIGHT",
		"GATEWAY_ADMISSION_CEILING_MULTIPLIER", "GATEWAY_ADMISSION_SYNC_WAIT_MS",
		"GATEWAY_ADMISSION_MAX_QUEUE", "GATEWAY_RATE_LIMIT_ENABLED",
		"GATEWAY_RATE_LIMIT_WINDOW_MS", "GATEWAY_RATE_LIMIT_MAX_REQUESTS",
		"GATEWAY_RATE_LIMIT_MAX", "GATEWAY_ADMISSION_MAX_INFLIGHT_PER_REPLICA",
		"GATEWAY_ADMISSION_RETRY_AFTER_MS", "MCP_CONNECT_TIMEOUT_MS", "MCP_REQUEST_TIMEOUT_MS",
		"GATEWAY_SPREAD_STATELESS_CALLS", "GATEWAY_METRICS_ENABLED", "NODE_ENV",
		"GATEWAY_AUTHORIZATION_MAX_STALE_MS", "GATEWAY_RECONNECT_INTERVAL_MS", "GATEWAY_HOST_ROUTES", "GATEWAY_LEARNED_TABLE",
		"GATEWAY_LEARNED_ENSURE_SCHEMA", "GATEWAY_TASK_TABLE", "GATEWAY_TASK_ENSURE_SCHEMA",
		"GATEWAY_INSTANCE_ID", "GATEWAY_CONTROL_TOKEN", "CONTROL_PLANE_TOKEN",
		"AUTH_MODE", "ANONYMOUS_SUBJECT", "ANONYMOUS_USERNAME", "ANONYMOUS_EMAIL",
		"ANONYMOUS_ISSUER", "ANONYMOUS_GROUPS", "ANONYMOUS_ROLES",
	} {
		t.Setenv(key, "")
	}
}

func TestLoadDefaults(t *testing.T) {
	clearConfigEnv(t) // t.Setenv, so no t.Parallel
	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Port != 8090 {
		t.Fatalf("Port = %d, want 8090", c.Port)
	}
	if c.ControlAddress != "http://127.0.0.1:8080" {
		t.Fatalf("ControlAddress = %q", c.ControlAddress)
	}
	if c.PollInterval != 5*time.Second {
		t.Fatalf("PollInterval = %v", c.PollInterval)
	}
	if c.LKGPath != "data/gateway-routes-lkg.json" || c.AuditPath != "data/audit-gateway.jsonl" {
		t.Fatalf("paths = %q %q", c.LKGPath, c.AuditPath)
	}
	if c.TaskTTL != time.Hour || c.TaskOrphanGrace != time.Minute {
		t.Fatalf("task ttl/grace = %v %v", c.TaskTTL, c.TaskOrphanGrace)
	}
	// Defaults must match the removed apps/gateway/src/admission.ts (ADMISSION_DEFAULTS) and
	// rateLimitFromEnv(): a divergent default is a silent behaviour change.
	if c.AdmissionMode != "off" || c.AdmissionCeilingMultiplier != 2 ||
		c.AdmissionSyncWaitMs != 3000 || c.AdmissionMaxQueue != 64 || c.AdmissionRetryAfterMs != 1000 {
		t.Fatalf("admission defaults = %+v", c)
	}
	if c.RateLimitWindow != time.Minute || c.RateLimitMaxReqs != 600 {
		t.Fatalf("rate limit defaults = %v %d", c.RateLimitWindow, c.RateLimitMaxReqs)
	}
	// The rate limiter defaults to ON in the Node Gateway; it used to default to
	// off here, which silently removed a protection the manifests assume.
	if !c.RateLimitEnabled {
		t.Fatal("the rate limiter must default to enabled")
	}
	if c.ConnectTimeout != 10*time.Second {
		t.Fatalf("ConnectTimeout = %v, want the MCP_CONNECT_TIMEOUT_MS default", c.ConnectTimeout)
	}
	if c.RequestTimeout != 60*time.Second {
		t.Fatalf("RequestTimeout = %v, want the MCP_REQUEST_TIMEOUT_MS default", c.RequestTimeout)
	}
	if !c.SpreadStatelessCalls {
		t.Fatal("SpreadStatelessCalls should default to true")
	}
	if !c.TaskEnsureSchema || !c.LearnedEnsureSchema {
		t.Fatal("ensure-schema flags should default to true")
	}
	if c.ReconnectInterval != 15*time.Second {
		t.Fatalf("ReconnectInterval = %v", c.ReconnectInterval)
	}
	if c.ManagerToken != "" || c.DatabaseURL != "" || c.DevAuth || c.MetricsEnabled {
		t.Fatalf("unexpected non-defaults: %+v", c)
	}
	if len(c.HostRoutes) != 0 {
		t.Fatalf("HostRoutes = %v", c.HostRoutes)
	}
}

func TestLoadOverrides(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("GATEWAY_PORT", "9999")
	t.Setenv("GATEWAY_CONTROL_ADDRESS", "mgr:8080/")
	t.Setenv("GATEWAY_POLL_INTERVAL_MS", "1500")
	t.Setenv("GATEWAY_TASK_TTL_MS", "2500")
	t.Setenv("GATEWAY_TASK_ORPHAN_GRACE_MS", "5s") // duration strings work too
	t.Setenv("GATEWAY_ADMISSION_MODE", "enforce")
	t.Setenv("GATEWAY_ADMISSION_MAX_IN_FLIGHT", "12")
	t.Setenv("GATEWAY_ADMISSION_CEILING_MULTIPLIER", "2.5")
	t.Setenv("GATEWAY_RATE_LIMIT_ENABLED", "true")
	t.Setenv("GATEWAY_RATE_LIMIT_MAX_REQUESTS", "7")
	t.Setenv("GATEWAY_SPREAD_STATELESS_CALLS", "false")
	t.Setenv("GATEWAY_METRICS_ENABLED", "1")
	t.Setenv("DEV_AUTH", "true")
	t.Setenv("NODE_ENV", "production")
	t.Setenv("GATEWAY_LEARNED_ENSURE_SCHEMA", "false")
	t.Setenv("GATEWAY_INSTANCE_ID", "gw-1")

	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Port != 9999 {
		t.Fatalf("Port = %d", c.Port)
	}
	if c.ControlAddress != "mgr:8080/" {
		t.Fatalf("ControlAddress = %q", c.ControlAddress)
	}
	if c.PollInterval != 1500*time.Millisecond {
		t.Fatalf("PollInterval = %v", c.PollInterval)
	}
	if c.TaskTTL != 2500*time.Millisecond {
		t.Fatalf("TaskTTL = %v", c.TaskTTL)
	}
	if c.TaskOrphanGrace != 5*time.Second {
		t.Fatalf("TaskOrphanGrace = %v", c.TaskOrphanGrace)
	}
	if c.AdmissionMode != "enforce" || c.AdmissionMaxInFlight != 12 || c.AdmissionCeilingMultiplier != 2.5 {
		t.Fatalf("admission = %+v", c)
	}
	if !c.RateLimitEnabled || c.RateLimitMaxReqs != 7 {
		t.Fatalf("rate limit = %v %d", c.RateLimitEnabled, c.RateLimitMaxReqs)
	}
	if c.SpreadStatelessCalls {
		t.Fatal("GATEWAY_SPREAD_STATELESS_CALLS=false must disable spreading")
	}
	if !c.MetricsEnabled || !c.DevAuth || !c.Production {
		t.Fatalf("flags = metrics=%v dev=%v prod=%v", c.MetricsEnabled, c.DevAuth, c.Production)
	}
	if c.LearnedEnsureSchema {
		t.Fatal("GATEWAY_LEARNED_ENSURE_SCHEMA=false must disable ensure")
	}
	if c.InstanceID != "gw-1" {
		t.Fatalf("InstanceID = %q", c.InstanceID)
	}
}

func TestLoadValidationErrors(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("GATEWAY_PORT", "70000")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "GATEWAY_PORT") {
		t.Fatalf("port validation error = %v", err)
	}

	// An unrecognised admission mode falls back to off instead of failing
	// startup, matching admissionFromEnv() in the removed apps/gateway/src/admission.ts:
	// refusing to boot where Node boots would break a rolling replacement.
	clearConfigEnv(t)
	t.Setenv("GATEWAY_ADMISSION_MODE", "bogus")
	c2, err2 := Load()
	if err2 != nil {
		t.Fatalf("Load with a bogus admission mode: %v", err2)
	}
	if c2.AdmissionMode != "off" {
		t.Fatalf("AdmissionMode = %q, want off", c2.AdmissionMode)
	}
	// The documented values are matched case-insensitively, as Node does.
	clearConfigEnv(t)
	t.Setenv("GATEWAY_ADMISSION_MODE", "ENFORCE")
	c3, err3 := Load()
	if err3 != nil {
		t.Fatalf("Load: %v", err3)
	}
	if c3.AdmissionMode != "enforce" {
		t.Fatalf("AdmissionMode = %q, want enforce", c3.AdmissionMode)
	}

	// Invalid numeric values fall back to the defaults rather than failing.
	clearConfigEnv(t)
	t.Setenv("GATEWAY_PORT", "not-a-number")
	t.Setenv("GATEWAY_POLL_INTERVAL_MS", "nonsense")
	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Port != 8090 || c.PollInterval != 5*time.Second {
		t.Fatalf("fallbacks not applied: %d %v", c.Port, c.PollInterval)
	}
}

func TestTableNamesAreValidatedAtLoad(t *testing.T) {
	// Both names are interpolated into DDL and SQL, so an injection attempt has
	// to be rejected before the process starts using it.
	for _, testCase := range []struct {
		env   string
		value string
	}{
		{"GATEWAY_TASK_TABLE", "mcp_platform.task_record; DROP TABLE x"},
		{"GATEWAY_TASK_TABLE", "task record"},
		{"GATEWAY_TASK_TABLE", "mcp_platform." + strings.Repeat("a", 41)},
		{"GATEWAY_LEARNED_TABLE", "mcp_platform.learned_resource; --"},
		{"GATEWAY_LEARNED_TABLE", "1learned"},
	} {
		clearConfigEnv(t)
		t.Setenv(testCase.env, testCase.value)
		if _, err := Load(); err == nil {
			t.Errorf("%s=%q was accepted", testCase.env, testCase.value)
		} else if !strings.Contains(err.Error(), testCase.env) {
			t.Errorf("%s error does not name the variable: %v", testCase.env, err)
		}
	}

	// A schema-qualified override stays legal.
	clearConfigEnv(t)
	t.Setenv("GATEWAY_TASK_TABLE", "analytics.task_record")
	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.TaskTable != "analytics.task_record" {
		t.Fatalf("TaskTable = %q", c.TaskTable)
	}
}

func TestManagerTokenPrecedence(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("GATEWAY_CONTROL_TOKEN", "a")
	t.Setenv("CONTROL_PLANE_TOKEN", "b")
	t.Setenv("INTERNAL_SERVICE_TOKEN", "c")
	c, _ := Load()
	if c.ManagerToken != "a" {
		t.Fatalf("ManagerToken = %q, want a", c.ManagerToken)
	}

	clearConfigEnv(t)
	t.Setenv("CONTROL_PLANE_TOKEN", "b")
	t.Setenv("INTERNAL_SERVICE_TOKEN", "c")
	c, _ = Load()
	if c.ManagerToken != "b" {
		t.Fatalf("ManagerToken = %q, want b", c.ManagerToken)
	}

	clearConfigEnv(t)
	t.Setenv("INTERNAL_SERVICE_TOKEN", "c")
	c, _ = Load()
	if c.ManagerToken != "c" {
		t.Fatalf("ManagerToken = %q, want c", c.ManagerToken)
	}
}

func TestDatabaseURLPrecedence(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("GATEWAY_DATABASE_URL", "postgres://explicit")
	t.Setenv("DATABASE_URL", "postgres://fallback")
	c, _ := Load()
	if c.DatabaseURL != "postgres://explicit" {
		t.Fatalf("DatabaseURL = %q", c.DatabaseURL)
	}

	clearConfigEnv(t)
	t.Setenv("DATABASE_URL", "postgres://fallback")
	c, _ = Load()
	if c.DatabaseURL != "postgres://fallback" {
		t.Fatalf("DatabaseURL = %q", c.DatabaseURL)
	}
}

func TestSigningKeySelection(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("GATEWAY_DOWNLOAD_SECRET", "dl-now")
	t.Setenv("GATEWAY_DOWNLOAD_SECRET_PREVIOUS", "dl-prev")
	t.Setenv("GATEWAY_TASK_SECRET", "task-now")
	t.Setenv("GATEWAY_TASK_SECRET_PREVIOUS", "task-prev")
	t.Setenv("INTERNAL_SERVICE_TOKEN", "internal")
	c, _ := Load()

	dl := c.DownloadKeys()
	if len(dl) != 2 || dl[0] != "dl-now" || dl[1] != "dl-prev" {
		t.Fatalf("DownloadKeys = %v", dl)
	}
	tasks := c.TaskKeys()
	// Order: task current, task previous, download current, download previous,
	// manager token — deduplicated.
	want := []string{"task-now", "task-prev", "dl-now", "dl-prev", "internal"}
	if strings.Join(tasks, ",") != strings.Join(want, ",") {
		t.Fatalf("TaskKeys = %v, want %v", tasks, want)
	}

	// With no dedicated secrets the download keys fall back to the internal
	// service token; the task keys include the manager token.
	clearConfigEnv(t)
	t.Setenv("INTERNAL_SERVICE_TOKEN", "internal")
	c, _ = Load()
	if dl := c.DownloadKeys(); len(dl) != 1 || dl[0] != "internal" {
		t.Fatalf("DownloadKeys fallback = %v", dl)
	}
	if tasks := c.TaskKeys(); len(tasks) != 1 || tasks[0] != "internal" {
		t.Fatalf("TaskKeys fallback = %v", tasks)
	}

	// Nothing configured at all -> empty key lists (task routing disabled).
	clearConfigEnv(t)
	c, _ = Load()
	if len(c.DownloadKeys()) != 0 || len(c.TaskKeys()) != 0 {
		t.Fatal("empty configuration must yield empty key lists")
	}
}

func TestHostRoutesParsing(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("GATEWAY_HOST_ROUTES", "Host-A=svc1, hostb = svc2 ,bad,=x,svc3=,  ")
	c, _ := Load()
	got := c.HostRoutes
	if len(got) != 2 {
		t.Fatalf("HostRoutes = %v", got)
	}
	if got["host-a"] != "svc1" || got["hostb"] != "svc2" {
		t.Fatalf("HostRoutes = %v", got)
	}
}

func TestPublicBaseURLNormalization(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("GATEWAY_PUBLIC_BASE_URL", "https://gateway.example.com/")
	c, _ := Load()
	if c.PublicBaseURL != "https://gateway.example.com" {
		t.Fatalf("PublicBaseURL = %q", c.PublicBaseURL)
	}

	// Invalid values are dropped (with a stderr warning), never kept.
	for _, bad := range []string{"gateway.example.com", "ftp://x", "://"} {
		clearConfigEnv(t)
		t.Setenv("GATEWAY_PUBLIC_BASE_URL", bad)
		c, err := Load()
		if err != nil {
			t.Fatalf("Load(%q): %v", bad, err)
		}
		if c.PublicBaseURL != "" {
			t.Fatalf("PublicBaseURL(%q) = %q, want empty", bad, c.PublicBaseURL)
		}
	}
}

func TestEnvHelpers(t *testing.T) {
	// No t.Parallel: t.Setenv forbids it.
	t.Setenv("TEST_ENV_BOOL", "True")
	if !envBool("TEST_ENV_BOOL") {
		t.Fatal("envBool should accept True")
	}
	t.Setenv("TEST_ENV_BOOL", "0")
	if envBool("TEST_ENV_BOOL") {
		t.Fatal("envBool should reject 0")
	}
	if !envIsFalse("TEST_ENV_BOOL") {
		t.Fatal("envIsFalse should accept 0")
	}

	if got, err := parseDuration("1500"); err != nil || got != 1500*time.Millisecond {
		t.Fatalf("numeric duration = %v", got)
	}
	if got, err := parseDuration("2m"); err != nil || got != 2*time.Minute {
		t.Fatalf("duration string = %v", got)
	}
	if _, err := parseDuration("junk"); err == nil {
		t.Fatal("invalid duration did not report a parse error")
	}

	t.Setenv("TEST_ENV_TRIMMED", "  padded  ")
	if got := envTrimmed("TEST_ENV_TRIMMED", "fb"); got != "padded" {
		t.Fatalf("envTrimmed = %q", got)
	}
	t.Setenv("TEST_ENV_TRIMMED", "   ")
	if got := envTrimmed("TEST_ENV_TRIMMED", "fb"); got != "fb" {
		t.Fatalf("envTrimmed fallback = %q", got)
	}
}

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

// TestLoadReadsThePlatformEnvFile pins the Gateway's half of the shared
// deployment contract.
//
// Both Node entry points call `loadEnvFile(resolve(PLATFORM_ROOT, ".env"))`
// before they read any other variable, and the documented deployment method is
// exactly that: a `.env` plus PLATFORM_ROOT. The Go Gateway ignored the file
// entirely, so such a deployment came up with none of its control-plane
// settings — with no error, since every one of them has a default.
func TestLoadReadsThePlatformEnvFile(t *testing.T) {
	root := t.TempDir()
	envFile := filepath.Join(root, ".env")
	if err := os.WriteFile(envFile, []byte(strings.Join([]string{
		"# the deployment's shared configuration",
		"GATEWAY_CONTROL_ADDRESS=http://control.internal:8080",
		"export GATEWAY_PUBLIC_BASE_URL=https://gateway.example.test",
		"",
	}, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	clearConfigEnv(t)
	t.Setenv("PLATFORM_ROOT", root)
	// clearConfigEnv marks the variables it knows about as *set to empty*, and an
	// empty-but-set variable wins over the file — exactly like
	// `process.loadEnvFile`. Unset them so the file is the only source here.
	for _, key := range []string{"GATEWAY_CONTROL_ADDRESS", "GATEWAY_PUBLIC_BASE_URL"} {
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}

	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.ControlAddress != "http://control.internal:8080" {
		t.Errorf("ControlAddress = %q, want the value from the env file", loaded.ControlAddress)
	}
	if loaded.PublicBaseURL != "https://gateway.example.test" {
		t.Errorf("PublicBaseURL = %q, want the exported value from the env file", loaded.PublicBaseURL)
	}

	// An explicitly set variable wins over the file, exactly like
	// `process.loadEnvFile` and `--env-file`.
	t.Setenv("GATEWAY_CONTROL_ADDRESS", "http://explicit.internal:8080")
	explicit, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if explicit.ControlAddress != "http://explicit.internal:8080" {
		t.Errorf("ControlAddress = %q, want the explicit value to win", explicit.ControlAddress)
	}
}

// TestLoadRejectsAMalformedEnvFile pins the failure mode.
//
// The Node entry point re-throws anything that is not ENOENT, and starting with a
// half-read configuration is worse than not starting: the operator gets one clear
// error instead of a service that silently uses defaults.
func TestLoadRejectsAMalformedEnvFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("NOT AN ASSIGNMENT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PLATFORM_ROOT", root)
	clearConfigEnv(t)
	if _, err := Load(); err == nil {
		t.Fatal("a malformed .env must fail the load")
	}

	// A missing file is not an error.
	t.Setenv("PLATFORM_ROOT", t.TempDir())
	if _, err := Load(); err != nil {
		t.Fatalf("a missing .env must be tolerated: %v", err)
	}
}
