package config

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/envfile"
	"github.com/mcp-platform/contracts/identity"
)

// Load reads configuration from environment variables with sensible defaults.
//
// `<PLATFORM_ROOT>/.env` is loaded first, exactly like the Node Gateway's
// `loadEnvFile(resolve(root, ".env"))`: both services of one deployment share that
// file, and a variable that is already set wins. The Gateway used to ignore it
// entirely, so a deployment configured the documented way (`.env` plus
// `PLATFORM_ROOT`) came up with none of its control-plane settings.
//
// The command line is deliberately *not* consulted here: Load stays a function of
// the environment so tests and callers cannot be perturbed by their own argv. The
// binary that has real arguments calls LoadWithArgs.
func Load() (*Config, error) {
	if err := envfile.LoadEnvFile(filepath.Join(platformRoot(), ".env")); err != nil {
		return nil, err
	}
	return load(nil)
}

// LoadWithArgs is Load plus the Gateway's command-line overrides, which win over
// the environment exactly as the Node Gateway's `argument("x") ?? process.env.X`
// does. Arguments are applied before validation, so an override is validated like
// any other value.
func LoadWithArgs(args []string) (*Config, error) {
	if err := envfile.LoadEnvFile(filepath.Join(platformRoot(), ".env")); err != nil {
		return nil, err
	}
	return load(args)
}

// platformRoot is PLATFORM_ROOT, or the working directory — the same root the
// Node entry point resolves before reading its .env.
func platformRoot() string {
	if root := strings.TrimSpace(os.Getenv("PLATFORM_ROOT")); root != "" {
		return root
	}
	workingDirectory, err := os.Getwd()
	if err != nil {
		// A missing working directory only means "no .env here"; every other
		// setting is still read from the environment.
		slog.Warn("could not determine the working directory; no .env will be loaded", "error", err)
		return "."
	}
	return workingDirectory
}

// load reads the configuration itself. It is separate from Load so the .env is
// always applied first, whatever a future caller does.
func load(args []string) (*Config, error) {
	c := &Config{
		Port:                       8090,
		ControlAddress:             "http://127.0.0.1:8080",
		PollInterval:               5 * time.Second,
		LKGPath:                    "data/gateway-routes-lkg.json",
		AuditPath:                  "data/audit-gateway.jsonl",
		AuditStoreEnabled:          !envIsFalse("GATEWAY_AUDIT_STORE_ENABLED"),
		AuditTable:                 envTrimmed("GATEWAY_AUDIT_TABLE", contracts.AuditEventDefaultTable),
		AuditTimeout:               5 * time.Second,
		DatabaseURL:                envTrimmed("GATEWAY_DATABASE_URL", envTrimmed("DATABASE_URL", "")),
		AuthMode:                   envTrimmed("AUTH_MODE", ""),
		KeycloakIssuer:             envTrimmed("KEYCLOAK_ISSUER", ""),
		KeycloakAudience:           envTrimmed("KEYCLOAK_AUDIENCE", ""),
		KeycloakJWKSURI:            envTrimmed("KEYCLOAK_JWKS_URI", ""),
		DevAuth:                    envStrictTrue("DEV_AUTH"),
		FastDBServiceURL:           envTrimmed("GATEWAY_FASTDB_SERVICE_URL", ""),
		FastDBAccessToken:          envTrimmed("GATEWAY_FASTDB_ACCESS_TOKEN", ""),
		FastDBDatabase:             envTrimmed("GATEWAY_FASTDB_DATABASE", ""),
		FastDBRequestTimeoutMS:     os.Getenv("GATEWAY_FASTDB_REQUEST_TIMEOUT_MS"),
		FastDBAllowInsecureHTTP:    os.Getenv("GATEWAY_FASTDB_ALLOW_INSECURE_HTTP"),
		DepartmentCacheTTLMS:       os.Getenv("GATEWAY_DEPARTMENT_CACHE_TTL_MS"),
		AnonymousSubject:           envTrimmed("ANONYMOUS_SUBJECT", ""),
		AnonymousUsername:          envTrimmed("ANONYMOUS_USERNAME", ""),
		AnonymousEmail:             envTrimmed("ANONYMOUS_EMAIL", ""),
		AnonymousIssuer:            envTrimmed("ANONYMOUS_ISSUER", ""),
		AnonymousGroups:            identity.SplitList(os.Getenv("ANONYMOUS_GROUPS"), nil),
		AnonymousRoles:             identity.SplitList(os.Getenv("ANONYMOUS_ROLES"), nil),
		PublicBaseURL:              normalizePublicBaseURL(envTrimmed("GATEWAY_PUBLIC_BASE_URL", "")),
		OAuthScopes:                strings.Fields(os.Getenv("GATEWAY_OAUTH_SCOPES")),
		DownloadSecret:             envTrimmed("GATEWAY_DOWNLOAD_SECRET", ""),
		DownloadSecretPrevious:     envTrimmed("GATEWAY_DOWNLOAD_SECRET_PREVIOUS", ""),
		TaskSecret:                 envTrimmed("GATEWAY_TASK_SECRET", ""),
		TaskSecretPrevious:         envTrimmed("GATEWAY_TASK_SECRET_PREVIOUS", ""),
		InternalServiceToken:       envTrimmed("INTERNAL_SERVICE_TOKEN", ""),
		TaskStoreEnabled:           envBool("GATEWAY_TASK_STORE_ENABLED"),
		TaskTTL:                    time.Hour,
		TaskOrphanGrace:            time.Minute,
		AdmissionMode:              admissionModeFromEnv(),
		AdmissionMaxInFlight:       firstNonZeroInt(envInt("GATEWAY_ADMISSION_MAX_INFLIGHT_PER_REPLICA", 0), envInt("GATEWAY_ADMISSION_MAX_IN_FLIGHT", 0)),
		AdmissionCeilingMultiplier: 2,
		AdmissionSyncWaitMs:        3000,
		AdmissionMaxQueue:          64,
		AdmissionRetryAfterMs:      1000,
		RateLimitEnabled:           !envIsFalse("GATEWAY_RATE_LIMIT_ENABLED"),
		RateLimitWindow:            time.Minute,
		RateLimitMaxReqs:           firstNonZeroInt(envInt("GATEWAY_RATE_LIMIT_MAX", 0), envInt("GATEWAY_RATE_LIMIT_MAX_REQUESTS", 600)),
		ConnectTimeout:             10 * time.Second,
		RequestTimeout:             60 * time.Second,
		SpreadStatelessCalls:       !envIsFalse("GATEWAY_SPREAD_STATELESS_CALLS"),
		MetricsEnabled:             envBool("GATEWAY_METRICS_ENABLED"),
		Production:                 os.Getenv("NODE_ENV") == "production",
		ReconnectInterval:          15 * time.Second,
		ShutdownDrain:              5 * time.Second,
		HostRoutes:                 parseHostRoutes(os.Getenv("GATEWAY_HOST_ROUTES")),
		LearnedTable:               "",
		LearnedEnsureSchema:        !envIsFalse("GATEWAY_LEARNED_ENSURE_SCHEMA"),
		LearnedEnabled:             !envIsFalse("GATEWAY_LEARNED_ENABLED"),
		LearnedTimeout:             3 * time.Second,
		TaskTable:                  "",
		TaskEnsureSchema:           !envIsFalse("GATEWAY_TASK_ENSURE_SCHEMA"),
		InstanceID:                 "",
	}

	if err := parseEnvironment(c); err != nil {
		return nil, fmt.Errorf("parse Gateway environment: %w", err)
	}

	// A non-positive MCP_REQUEST_TIMEOUT_MS keeps the default bound: reading it
	// as "no bound" would drop the only limit on a downstream call, and reading
	// it as 0s would fail every forward instantly. The parse above already keeps
	// the default for a non-numeric value; this covers "0" and negatives, so the
	// resolved config always carries a usable bound.
	if c.RequestTimeout <= 0 {
		c.RequestTimeout = 60 * time.Second
	}

	// A negative drain would mean "wait forever", which is the opposite of
	// what an unset or nonsensical value should mean; treat it as disabled.
	if c.ShutdownDrain < 0 {
		c.ShutdownDrain = 0
	}

	// Command line after the environment, so a flag wins like the Node
	// `argument("x") ?? process.env.X`, and before validate() below so an
	// override is checked like any other value.
	if err := applyArgs(c, args); err != nil {
		return nil, err
	}

	// Manager token: prefer explicit, fall back to control-plane or internal token.
	c.ManagerToken = firstNonEmpty(
		envTrimmed("GATEWAY_CONTROL_TOKEN", ""),
		envTrimmed("CONTROL_PLANE_TOKEN", ""),
		c.InternalServiceToken,
	)

	if err := c.validate(); err != nil {
		return nil, err
	}
	return c, nil
}
