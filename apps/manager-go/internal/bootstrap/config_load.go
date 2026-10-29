package bootstrap

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mcp-platform/contracts/envfile"
	"github.com/mcp-platform/manager/internal/foundation/configvalue"
	"github.com/mcp-platform/manager/internal/foundation/ports"
	"github.com/mcp-platform/manager/internal/platform"
)

// Load reads and resolves the Manager configuration from the environment.
//
// It loads `<PLATFORM_ROOT>/.env` first (real environment variables win), then
// resolves every path against the platform root and probes for a usable port
// exactly as loadManagerConfig() did.
//
// A value that can only be rejected later — an invalid PLATFORM_HOSTING_MODE —
// is logged here and reported by Initialize. A missing production control token
// is not: it fails Load, because starting with a published fallback credential
// on the control-plane endpoints is worse than not starting.
func Load() (*Config, error) {
	root := resolveRoot()
	// Same order as the Node entry point: the root is resolved first (from
	// PLATFORM_ROOT or the working directory), then `<root>/.env` is loaded
	// before any other variable is read. A file that cannot be parsed is fatal,
	// exactly like `loadEnvFile`, which the Manager tolerates only when it is
	// missing.
	if err := envfile.LoadEnvFile(filepath.Join(root, ".env")); err != nil {
		return nil, err
	}

	hostFlag, _ := flagValue("host")
	managerHost := configvalue.FirstNonEmpty(hostFlag, strings.TrimSpace(os.Getenv("MANAGER_HOST")), "127.0.0.1")
	requestedPort := resolveRequestedPort()
	port := requestedPort
	if selected, err := ports.Select(requestedPort, "Platform", managerHost); err != nil {
		slog.Warn("could not probe for an available port; keeping the requested one", "port", requestedPort, "error", err)
	} else {
		port = selected
	}

	// BASE_URL wins; MANAGER_BASE_URL is a Go-era alias kept so an environment
	// set before the consolidation is not silently reset (the TypeScript Manager
	// never read it).
	baseURL := configvalue.FirstNonEmpty(strings.TrimSpace(os.Getenv("BASE_URL")),
		strings.TrimSpace(os.Getenv("MANAGER_BASE_URL")), fmt.Sprintf("http://localhost:%d", port))

	configPath := resolvePath(root, configvalue.FirstNonEmpty(os.Getenv("PLATFORM_CONFIG_PATH"), filepath.Join(root, "config", "platform.json")))
	auditPath := resolvePath(root, configvalue.FirstNonEmpty(os.Getenv("AUDIT_LOG_PATH"), filepath.Join(root, "data", "audit.jsonl")))
	dataDir := resolveDataDir(root)
	sourcesDir := resolvePath(root, configvalue.FirstNonEmpty(os.Getenv("MCP_SOURCES_DIR"), filepath.Join(root, "mcp-services")))
	repositoriesFile := strings.TrimSpace(os.Getenv("MCP_REPOSITORIES_FILE"))
	if repositoriesFile != "" {
		repositoriesFile = resolvePath(root, repositoriesFile)
	}

	// CONSOLE_DIST_DIR wins; WEB_APP_ROOT is the same Go-era alias as above.
	webAppRoot := configvalue.FirstNonEmpty(strings.TrimSpace(os.Getenv("CONSOLE_DIST_DIR")), strings.TrimSpace(os.Getenv("WEB_APP_ROOT")))
	if webAppRoot != "" {
		webAppRoot = resolvePath(root, webAppRoot)
		slog.Info("[console] serving the built UI bundle", "root", webAppRoot)
	}

	// Local source discovery and the runtime control plane are the two inputs
	// auto detection reads. Initialize resolves them into a hosting mode.
	// LOCAL_SOURCES_ENABLED and RUNTIME_CONTROL_ENABLED are Go-era aliases of the
	// same switches (the TypeScript Manager never read them); the ENABLE_/DISABLE_
	// variables take precedence.
	sourceMCPEnabled := hasFlag("source-mcp") ||
		strings.EqualFold(strings.TrimSpace(os.Getenv("ENABLE_SOURCE_MCP")), "true") ||
		envBool("LOCAL_SOURCES_ENABLED")
	runtimeControlEnabled := !strings.EqualFold(strings.TrimSpace(os.Getenv("DISABLE_RUNTIME_CONTROL")), "true")
	if envIsFalse("RUNTIME_CONTROL_ENABLED") {
		runtimeControlEnabled = false
	}
	hostingMode := strings.TrimSpace(os.Getenv("PLATFORM_HOSTING_MODE"))
	if resolved, err := platform.ResolveHostingMode(hostingMode, sourceMCPEnabled, runtimeControlEnabled); err != nil {
		slog.Error("invalid hosting mode configuration", "error", err)
	} else {
		slog.Info("[mode] hosting", "mode", resolved.Mode, "detectedBy", resolved.DetectedBy, "capabilities", resolved.Capabilities)
		if resolved.Mode == platform.HostingGit && sourceMCPEnabled {
			slog.Info("[mode] local source discovery is disabled in git hosting mode")
		}
	}

	runtimeProvider := "docker"
	if strings.EqualFold(strings.TrimSpace(os.Getenv("RUNTIME_PROVIDER")), "kubernetes") {
		runtimeProvider = "kubernetes"
	}

	runtimeBuildRoot := strings.TrimSpace(os.Getenv("RUNTIME_BUILD_ROOT"))
	if runtimeBuildRoot == "" {
		runtimeBuildRoot = filepath.Join(dataDir, "runtime-agent", "build-cache")
	} else {
		runtimeBuildRoot = resolvePath(root, runtimeBuildRoot)
	}

	gatewayInternalURL := configvalue.FirstNonEmpty(strings.TrimSpace(os.Getenv("GATEWAY_INTERNAL_URL")), "http://127.0.0.1:8090")
	gatewayNodes := parseGatewayNodes(os.Getenv("GATEWAY_NODES"))
	internalServiceToken := strings.TrimSpace(os.Getenv("INTERNAL_SERVICE_TOKEN"))

	controlToken, err := resolveControlToken()
	if err != nil {
		return nil, err
	}

	cfg := &Config{
		ManagementMCPEnabled:      strings.EqualFold(strings.TrimSpace(os.Getenv("MANAGER_MCP_ENABLED")), "true"),
		ManagementMCPWriteEnabled: strings.EqualFold(strings.TrimSpace(os.Getenv("MANAGER_MCP_WRITE_ENABLED")), "true"),
		Port:                      port,
		BaseURL:                   baseURL,
		DatabaseURL:               strings.TrimSpace(os.Getenv("DATABASE_URL")),
		InternalServiceToken:      internalServiceToken,
		ControlToken:              controlToken,
		ConsoleAccessToken:        configvalue.FirstNonEmpty(strings.TrimSpace(os.Getenv("MANAGER_CONSOLE_TOKEN")), strings.TrimSpace(os.Getenv("CONSOLE_ACCESS_TOKEN"))),
		PlatformConfigPath:        configPath,
		AuditLogPath:              auditPath,
		AuditRetentionDays:        resolveAuditRetentionDays(os.Getenv("AUDIT_RETENTION_DAYS")),
		SchemaStrict:              envBool("MCP_SCHEMA_STRICT"),
		McpSourcesDir:             sourcesDir,
		RepositoriesFile:          repositoriesFile,
		LocalProcessStartTimeout:  120 * time.Second,
		DataDir:                   dataDir,
		WebAppRoot:                webAppRoot,
		HostingMode:               hostingMode,
		LocalSourcesEnabled:       sourceMCPEnabled,
		RuntimeControlEnabled:     runtimeControlEnabled,
		RuntimeProvider:           runtimeProvider,
		KubeNamespace:             configvalue.FirstNonEmpty(strings.TrimSpace(os.Getenv("MCP_KUBE_NAMESPACE")), "default"),
		ImageNamespace:            strings.TrimSpace(os.Getenv("IMAGE_NAMESPACE")),
		RegistryPort:              5000,
		ImageBuilder:              configvalue.FirstNonEmpty(strings.TrimSpace(os.Getenv("IMAGE_BUILDER")), "mcp-builder"),
		McpInternalNetwork:        configvalue.FirstNonEmpty(strings.TrimSpace(os.Getenv("MCP_INTERNAL_NETWORK")), "mcp-internal"),
		RuntimeBuildRoot:          runtimeBuildRoot,
		RuntimeEnvironmentID:      configvalue.FirstNonEmpty(strings.TrimSpace(os.Getenv("RUNTIME_ENVIRONMENT_ID")), "local"),
		GatewayInternalURL:        gatewayInternalURL,
		GatewayPublicBaseURL:      strings.TrimSpace(os.Getenv("GATEWAY_PUBLIC_BASE_URL")),
		GatewayNodes:              gatewayNodes,
		PlatformRoot:              root,

		ManagerHost:            managerHost,
		DataBackend:            resolveDataBackend(),
		GatewaySnapshotTable:   configvalue.FirstNonEmpty(strings.TrimSpace(os.Getenv("GATEWAY_SNAPSHOT_TABLE")), "mcp_platform.gateway_snapshot"),
		GatewaySnapshotPath:    resolvePath(root, configvalue.FirstNonEmpty(os.Getenv("GATEWAY_SNAPSHOT_PATH"), filepath.Join(dataDir, "gateway-control-snapshot.json"))),
		GatewayPollInterval:    5 * time.Second,
		GatewayApplyTimeout:    15 * time.Second,
		ManagerGatewayToken:    strings.TrimSpace(os.Getenv("MANAGER_GATEWAY_TOKEN")),
		GatewayDownloadSecret:  configvalue.FirstNonEmpty(strings.TrimSpace(os.Getenv("GATEWAY_DOWNLOAD_SECRET")), internalServiceToken),
		SSHKeyDirectory:        resolvePath(root, configvalue.FirstNonEmpty(os.Getenv("MCP_SSH_KEY_DIR"), filepath.Join(dataDir, "ssh"))),
		LocalRuntimeDirectory:  resolvePath(root, configvalue.FirstNonEmpty(os.Getenv("LOCAL_MCP_RUNTIME_DIR"), filepath.Join(dataDir, "local-runtimes"))),
		BuildConcurrency:       1,
		BuildTimeout:           20 * time.Minute,
		BuildkitAddress:        strings.TrimSpace(os.Getenv("BUILDKIT_ADDRESS")),
		MigrateJSONToPG:        strings.EqualFold(strings.TrimSpace(os.Getenv("MIGRATE_JSON_TO_PG")), "true"),
		KubeImagePullSecret:    strings.TrimSpace(os.Getenv("MCP_KUBE_IMAGE_PULL_SECRET")),
		KubeStorageClass:       strings.TrimSpace(os.Getenv("MCP_KUBE_STORAGE_CLASS")),
		PodRefreshInterval:     15 * time.Second,
		LocalWatchPollInterval: time.Second,
		LocalWatchIgnore:       commaSeparated(os.Getenv("LOCAL_MCP_WATCH_IGNORE")),
		LocalWatchExtensions:   commaSeparated(os.Getenv("LOCAL_MCP_WATCH_EXTENSIONS")),
		LocalWatchFiles:        commaSeparated(os.Getenv("LOCAL_MCP_WATCH_FILES")),
		DevAuth:                envBool("DEV_AUTH"),
		RuntimeMode:            configvalue.FirstNonEmpty(strings.TrimSpace(os.Getenv("RUNTIME_MODE")), "local"),
	}
	if err := parseEnvironment(cfg); err != nil {
		return nil, err
	}
	if cfg.BuildConcurrency < 1 {
		cfg.BuildConcurrency = 1
	}
	return cfg, nil
}
