package config

import (
	"strings"
	"testing"
	"time"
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
		"GATEWAY_AUTHORIZATION_MAX_STALE_MS", "GATEWAY_RECONNECT_INTERVAL_MS", "GATEWAY_SHUTDOWN_DRAIN_MS", "GATEWAY_HOST_ROUTES", "GATEWAY_LEARNED_TABLE",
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
	if c.ShutdownDrain != 5*time.Second {
		t.Fatalf("ShutdownDrain = %v, want the GATEWAY_SHUTDOWN_DRAIN_MS default", c.ShutdownDrain)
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
func TestLoadShutdownDrain(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("GATEWAY_SHUTDOWN_DRAIN_MS", "2500")
	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.ShutdownDrain != 2500*time.Millisecond {
		t.Fatalf("ShutdownDrain = %v, want 2500ms", c.ShutdownDrain)
	}

	// A negative value must not turn the drain into an unbounded wait.
	t.Setenv("GATEWAY_SHUTDOWN_DRAIN_MS", "-1")
	c, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.ShutdownDrain != 0 {
		t.Fatalf("ShutdownDrain = %v, want 0 for a negative value", c.ShutdownDrain)
	}
}
