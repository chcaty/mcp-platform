// Package config resolves the Gateway's configuration from the environment, the
// platform `.env` and the four command-line arguments, then validates it once at
// startup so a misconfigured process fails before it serves traffic.
package config

import (
	"fmt"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/identity"
)

// Config holds all runtime configuration for the Gateway node.
type Config struct {
	// Network
	Port int `env:"GATEWAY_PORT"`

	// Control plane
	ControlAddress string        `env:"GATEWAY_CONTROL_ADDRESS"`
	PollInterval   time.Duration `env:"GATEWAY_POLL_INTERVAL_MS"`
	ManagerToken   string

	// Persistence
	LKGPath   string `env:"GATEWAY_LKG_PATH"`
	AuditPath string `env:"GATEWAY_AUDIT_PATH"`
	// AuditStoreEnabled routes audit events to the shared PostgreSQL table
	// instead of only the JSONL file (GATEWAY_AUDIT_STORE_ENABLED).
	AuditStoreEnabled bool
	// AuditTable is the schema-qualified audit table.
	AuditTable string
	// AuditTimeout bounds one audit insert.
	AuditTimeout time.Duration `env:"GATEWAY_AUDIT_TIMEOUT_MS"`

	// Database (optional; enables shared stores)
	DatabaseURL string

	// Auth
	//
	// AuthMode is AUTH_MODE: keycloak (the default), trusted-gateway or none.
	// It selects how a caller is identified; see identity.Options for the rules.
	AuthMode         string
	KeycloakIssuer   string
	KeycloakAudience string
	KeycloakJWKSURI  string
	DevAuth          bool
	PublicBaseURL    string
	OAuthResourceURL string `env:"GATEWAY_OAUTH_RESOURCE_URL"`
	OAuthScopes      []string

	// FastDB department mapping (GATEWAY_FASTDB_*). All three coordinates must be
	// configured together; a partial set is a startup failure, because a Gateway
	// that half-resolves departments would forward users with no department and
	// no way for the downstream MCP to tell why.
	FastDBServiceURL        string
	FastDBAccessToken       string
	FastDBDatabase          string
	FastDBRequestTimeoutMS  string
	FastDBAllowInsecureHTTP string
	DepartmentCacheTTLMS    string

	// Anonymous identity used by AUTH_MODE=none (the ANONYMOUS_* variables).
	AnonymousSubject  string
	AnonymousUsername string
	AnonymousEmail    string
	AnonymousIssuer   string
	AnonymousGroups   []string
	AnonymousRoles    []string

	// Signing keys
	DownloadSecret         string
	DownloadSecretPrevious string
	TaskSecret             string
	TaskSecretPrevious     string
	InternalServiceToken   string

	// Task store
	TaskStoreEnabled bool
	TaskTTL          time.Duration `env:"GATEWAY_TASK_TTL_MS"`
	TaskOrphanGrace  time.Duration `env:"GATEWAY_TASK_ORPHAN_GRACE_MS"`

	// Admission
	AdmissionMode              string // "off", "observe", "enforce"
	AdmissionMaxInFlight       int
	AdmissionCeilingMultiplier float64 `env:"GATEWAY_ADMISSION_CEILING_MULTIPLIER"`
	AdmissionSyncWaitMs        int     `env:"GATEWAY_ADMISSION_SYNC_WAIT_MS"`
	AdmissionMaxQueue          int     `env:"GATEWAY_ADMISSION_MAX_QUEUE"`
	// AdmissionRetryAfterMs is the retry delay suggested to a rejected caller.
	AdmissionRetryAfterMs int `env:"GATEWAY_ADMISSION_RETRY_AFTER_MS"`

	// Rate limiting
	RateLimitEnabled bool
	RateLimitWindow  time.Duration `env:"GATEWAY_RATE_LIMIT_WINDOW_MS"`
	RateLimitMaxReqs int

	// ConnectTimeout bounds one downstream MCP connection attempt
	// (MCP_CONNECT_TIMEOUT_MS).
	ConnectTimeout time.Duration `env:"MCP_CONNECT_TIMEOUT_MS"`
	// RequestTimeout bounds one forwarded downstream MCP request
	// (MCP_REQUEST_TIMEOUT_MS). Every forwarding path shares it, unlike the Node
	// Gateway where the SDK client calls and the raw Tasks requests each needed
	// their own configuration. Unset, non-numeric or non-positive keeps the 60s
	// default rather than meaning "no bound".
	RequestTimeout time.Duration `env:"MCP_REQUEST_TIMEOUT_MS"`

	// Behaviour
	SpreadStatelessCalls  bool
	MetricsEnabled        bool
	Production            bool
	ReconnectInterval     time.Duration `env:"GATEWAY_RECONNECT_INTERVAL_MS"`
	AuthorizationMaxStale time.Duration `env:"GATEWAY_AUTHORIZATION_MAX_STALE_MS"`
	// ShutdownDrain is how long a terminating replica keeps serving after
	// SIGTERM while it reports itself unready, so endpoint removal can
	// propagate before the listener closes (GATEWAY_SHUTDOWN_DRAIN_MS).
	// Zero disables the pause.
	ShutdownDrain time.Duration `env:"GATEWAY_SHUTDOWN_DRAIN_MS"`

	// Host routing
	HostRoutes map[string]string

	// Learned resources
	LearnedTable        string `env:"GATEWAY_LEARNED_TABLE"`
	LearnedEnsureSchema bool
	// LearnedEnabled turns the shared dynamic-resource routing table on
	// (GATEWAY_LEARNED_ENABLED). The node-local cache is always present.
	LearnedEnabled bool
	// LearnedTimeout bounds one mirror call to the Manager.
	LearnedTimeout time.Duration `env:"GATEWAY_LEARNED_TIMEOUT_MS"`

	// Task table
	TaskTable        string `env:"GATEWAY_TASK_TABLE"`
	TaskEnsureSchema bool

	// Instance identity
	InstanceID string `env:"GATEWAY_INSTANCE_ID"`
}

// IdentityOptions resolves the authentication configuration the shared identity
// package consumes. `jwks` may be nil while only validating.
func (c *Config) IdentityOptions(jwks *identity.JWKSClient, mapping *contracts.ClaimMapping) identity.Options {
	return identity.Options{
		Mode: identity.Mode(c.AuthMode),
		Keycloak: identity.Keycloak{
			Issuer:   c.KeycloakIssuer,
			Audience: c.KeycloakAudience,
			JWKSURI:  c.KeycloakJWKSURI,
		},
		DevAuth:      c.DevAuth,
		Production:   c.Production,
		ClaimMapping: mapping,
		JWKS:         jwks,
		Intranet:     c.IntranetIdentity(),
	}
}

// DepartmentOptions returns the FastDB environment values.
func (c *Config) DepartmentOptions() identity.FastDBDepartmentOptions {
	return identity.FastDBDepartmentOptions{
		ServiceURL:        c.FastDBServiceURL,
		AccessToken:       c.FastDBAccessToken,
		Database:          c.FastDBDatabase,
		RequestTimeoutMS:  c.FastDBRequestTimeoutMS,
		CacheTTLMS:        c.DepartmentCacheTTLMS,
		AllowInsecureHTTP: c.FastDBAllowInsecureHTTP,
	}
}

// IntranetIdentity is the identity every request runs as when AUTH_MODE=none.
func (c *Config) IntranetIdentity() *contracts.UserContext {
	return identity.IntranetIdentity(identity.IntranetOptions{
		Subject:  c.AnonymousSubject,
		Username: c.AnonymousUsername,
		Email:    c.AnonymousEmail,
		Issuer:   c.AnonymousIssuer,
		Groups:   c.AnonymousGroups,
		Roles:    c.AnonymousRoles,
	})
}

func (c *Config) validate() error {
	if c.AuthorizationMaxStale < 0 {
		return fmt.Errorf("GATEWAY_AUTHORIZATION_MAX_STALE_MS must not be negative")
	}
	if err := c.validateOAuth(); err != nil {
		return err
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("invalid GATEWAY_PORT: %d", c.Port)
	}
	// Authentication is validated where the process starts, not on the first
	// request: an unusable configuration must stop the Gateway rather than let
	// it serve as if every caller were anonymous. This is stricter than the Node
	// Gateway, which throws from createAuthenticator on the first request or the
	// first snapshot; the outcome — no MCP traffic — is the same.
	if err := c.IdentityOptions(nil, nil).Validate(); err != nil {
		return fmt.Errorf("invalid authentication configuration: %w", err)
	}
	// Table names are interpolated into DDL and SQL, so they are validated where
	// they enter the process rather than at the point of use. The contract's
	// parser is the same one the Manager uses, which also enforces the length
	// bound that keeps generated index names inside PostgreSQL's 63-byte limit.
	if c.TaskTable != "" {
		if _, err := contracts.ParseQualifiedTable("Task-record", c.TaskTable, 40); err != nil {
			return fmt.Errorf("invalid GATEWAY_TASK_TABLE: %w", err)
		}
	}
	if c.LearnedTable != "" {
		if _, err := contracts.ParseQualifiedTable("Learned-resource", c.LearnedTable, 40); err != nil {
			return fmt.Errorf("invalid GATEWAY_LEARNED_TABLE: %w", err)
		}
	}
	return nil
}

// DownloadKeys returns signing keys in priority order (current first, then previous).
func (c *Config) DownloadKeys() []string {
	var keys []string
	for _, k := range []string{c.DownloadSecret, c.DownloadSecretPrevious} {
		if k != "" {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 && c.InternalServiceToken != "" {
		keys = append(keys, c.InternalServiceToken)
	}
	return keys
}

// TaskKeys returns all keys that may have signed task tokens.
func (c *Config) TaskKeys() []string {
	seen := make(map[string]bool)
	var keys []string
	for _, k := range []string{
		c.TaskSecret, c.TaskSecretPrevious,
		c.DownloadSecret, c.DownloadSecretPrevious,
		c.ManagerToken,
	} {
		if k != "" && !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	return keys
}
