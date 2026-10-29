// Package bootstrap resolves the Manager's startup configuration, prepares the
// shared platform state and validates the tools the selected hosting mode needs.
package bootstrap

import (
	"time"
)

// developmentControlToken is the control credential used when none is
// configured outside production. It mirrors DEVELOPMENT_CONTROL_TOKEN in
// the removed apps/manager/src/bootstrap/config.ts and must never reach a real deployment.
const developmentControlToken = "dev-control-token"

// defaultAuditRetentionDays mirrors AUDIT_RETENTION_DEFAULT_DAYS in
// the removed packages/contracts/src/audit-log.ts.
const defaultAuditRetentionDays = 90

// DataBackendPostgres is the DATA_BACKEND value that selects the PostgreSQL
// state documents. Every other value (including empty) keeps the JSON files.
const DataBackendPostgres = "postgres"

// Config is the fully resolved Manager bootstrap configuration.
//
// Model management authorization is separate from Gateway MCP
// user identity (including Playground simulated users) is a separate concern;
// its Keycloak settings do not belong in this configuration.
type Config struct {
	// Port is the HTTP port the Manager listens on.
	Port int
	// BaseURL is the externally visible Manager origin.
	BaseURL string
	// DatabaseURL is the PostgreSQL connection string; empty disables persistence.
	DatabaseURL string
	// InternalServiceToken authenticates Manager-to-Gateway calls.
	InternalServiceToken string
	// ControlToken authenticates the Gateway control-plane endpoints.
	ControlToken string
	// ConsoleAccessToken, when set, gates the management API behind the Console.
	ConsoleAccessToken string
	// Management MCP tools require separately issued authorization codes.
	ManagementMCPEnabled      bool
	ManagementMCPWriteEnabled bool
	// PlatformConfigPath is the platform configuration document.
	PlatformConfigPath string
	// AuditLogPath is the JSON audit log path used by the file backend.
	AuditLogPath string
	// AuditRetentionDays bounds PostgreSQL audit history; 0 keeps everything.
	AuditRetentionDays int
	// SchemaStrict refuses to start when the schema pass fails, instead of
	// serving with whatever subset of the schema could be created.
	SchemaStrict bool
	// McpSourcesDir is the local MCP source discovery directory.
	McpSourcesDir string
	// RepositoriesFile is an optional authoritative repository JSON document.
	RepositoriesFile string
	// DataDir is the runtime state directory.
	DataDir string
	// LocalProcessStartTimeout bounds how long a supervised local service may
	// take to answer its health probe (LOCAL_MCP_START_TIMEOUT_MS).
	LocalProcessStartTimeout time.Duration `env:"LOCAL_MCP_START_TIMEOUT_MS"`
	// WebAppRoot is the built Console bundle directory; empty serves the
	// embedded placeholder shell.
	WebAppRoot string
	// HostingMode is the raw PLATFORM_HOSTING_MODE value: auto, local or git.
	// Initialize resolves it into a platform.HostingModeInfo.
	HostingMode string
	// LocalSourcesEnabled requests local MCP source discovery.
	LocalSourcesEnabled bool
	// RuntimeControlEnabled requests the runtime control plane.
	RuntimeControlEnabled bool
	// RuntimeProvider is the MCP instance provider: docker or kubernetes.
	RuntimeProvider string
	// KubeNamespace is the namespace MCP workloads are created in.
	KubeNamespace string
	// ImageNamespace is the registry namespace built images are pushed to.
	ImageNamespace string
	// RegistryPort is the host port of the built-in image registry.
	RegistryPort int `env:"REGISTRY_PORT"`
	// ImageBuilder is the BuildKit builder name.
	ImageBuilder string
	// McpInternalNetwork is the docker network MCP instances join.
	McpInternalNetwork string
	// RuntimeBuildRoot is the runtime build cache directory.
	RuntimeBuildRoot string
	// RuntimeEnvironmentID identifies this runtime environment.
	RuntimeEnvironmentID string
	// GatewayInternalURL is the Manager-to-Gateway base URL.
	GatewayInternalURL string
	// GatewayPublicBaseURL is the public Gateway origin used for signed links.
	GatewayPublicBaseURL string
	// GatewayNodes are the Gateway base URLs shown on the Settings page.
	GatewayNodes []string
	// PlatformRoot is the resolved platform root the Manager reads .env from.
	PlatformRoot string

	// ManagerHost is the interface the Manager binds to (MANAGER_HOST, or the
	// --host argument). It also seeds the available-port probe.
	ManagerHost string
	// DataBackend is DATA_BACKEND: "json" (file documents, the default) or
	// "postgres" (DATABASE_URL required).
	DataBackend string
	// GatewaySnapshotTable is the PostgreSQL table holding the route snapshot
	// (GATEWAY_SNAPSHOT_TABLE).
	GatewaySnapshotTable string
	// GatewaySnapshotPath is the JSON document the file backend persists the
	// route snapshot to (GATEWAY_SNAPSHOT_PATH).
	GatewaySnapshotPath string
	// GatewayPollInterval is how often the Gateway is expected to poll
	// (GATEWAY_POLL_INTERVAL_MS).
	GatewayPollInterval time.Duration `env:"GATEWAY_POLL_INTERVAL_MS"`
	// GatewayApplyTimeout bounds how long the Manager waits for the Gateway to
	// acknowledge a published route revision (GATEWAY_APPLY_TIMEOUT_MS).
	GatewayApplyTimeout time.Duration `env:"GATEWAY_APPLY_TIMEOUT_MS"`
	// ManagerGatewayToken authenticates the Manager to the Gateway's MCP
	// endpoint (MANAGER_GATEWAY_TOKEN); empty falls back to the control token.
	ManagerGatewayToken string
	// GatewayDownloadSecret signs Gateway download links
	// (GATEWAY_DOWNLOAD_SECRET); empty falls back to the internal service token.
	GatewayDownloadSecret string
	// SSHKeyDirectory holds the generated Ed25519 deploy keys (MCP_SSH_KEY_DIR).
	SSHKeyDirectory string
	// LocalRuntimeDirectory supervises local source MCPs
	// (LOCAL_MCP_RUNTIME_DIR).
	LocalRuntimeDirectory string
	// BuildConcurrency is how many image builds may overlap
	// (MCP_BUILD_CONCURRENCY); it is clamped to at least 1.
	BuildConcurrency int `env:"MCP_BUILD_CONCURRENCY"`
	// BuildTimeout bounds how long a pipeline waits for its build
	// (MCP_BUILD_TIMEOUT_MS). pipeline.Manager reads the same variable directly; the
	// field exists so the resolved value is inspectable.
	BuildTimeout time.Duration `env:"MCP_BUILD_TIMEOUT_MS"`
	// BuildkitAddress is the buildkitd endpoint (BUILDKIT_ADDRESS).
	BuildkitAddress string
	// MigrateJSONToPG enables the one-time import of legacy JSON documents into
	// PostgreSQL (MIGRATE_JSON_TO_PG=true).
	MigrateJSONToPG bool
	// KubeImagePullSecret is the image pull secret of MCP workloads
	// (MCP_KUBE_IMAGE_PULL_SECRET).
	KubeImagePullSecret string
	// KubeStorageClass is the storage class of MCP volume claims
	// (MCP_KUBE_STORAGE_CLASS).
	KubeStorageClass string
	// PodRefreshInterval is how often replica topology is re-read
	// (MCP_POD_REFRESH_INTERVAL_MS; 0 disables the tick).
	PodRefreshInterval time.Duration `env:"MCP_POD_REFRESH_INTERVAL_MS"`
	// LocalWatchPollInterval is the local source watcher's poll interval
	// (LOCAL_MCP_WATCH_POLL_MS).
	LocalWatchPollInterval time.Duration `env:"LOCAL_MCP_WATCH_POLL_MS"`
	// LocalWatchIgnore, LocalWatchExtensions and LocalWatchFiles are the local
	// source watcher's filters (LOCAL_MCP_WATCH_IGNORE / _EXTENSIONS / _FILES).
	LocalWatchIgnore     []string
	LocalWatchExtensions []string
	LocalWatchFiles      []string
	// DevAuth is the legacy DEV_AUTH switch of the pre-consolidation config.
	DevAuth bool
	// RuntimeMode is the legacy RUNTIME_MODE value ("local", "docker" or
	// "kubernetes"). It is superseded by RuntimeProvider and HostingMode and is
	// retained only so the variable is not silently dropped.
	RuntimeMode string
}
