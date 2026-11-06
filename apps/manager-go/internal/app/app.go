// Package app is the Manager composition root. Domain packages do not depend on it.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/mcp-platform/manager/internal/adminapi"
	"github.com/mcp-platform/manager/internal/authorization"
	"github.com/mcp-platform/manager/internal/bootstrap"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/build/buildkit"
	"github.com/mcp-platform/manager/internal/control"
	"github.com/mcp-platform/manager/internal/deploy"
	"github.com/mcp-platform/manager/internal/foundation/configvalue"
	gatewaynodes "github.com/mcp-platform/manager/internal/gateway/nodes"
	gatewaypublish "github.com/mcp-platform/manager/internal/gateway/publish"
	localhosting "github.com/mcp-platform/manager/internal/hosting/local"
	localprocess "github.com/mcp-platform/manager/internal/hosting/local/process"
	"github.com/mcp-platform/manager/internal/managementmcp"
	mcpchecks "github.com/mcp-platform/manager/internal/mcp/checks"
	mcpregistry "github.com/mcp-platform/manager/internal/mcp/registry"
	"github.com/mcp-platform/manager/internal/ownership"
	"github.com/mcp-platform/manager/internal/pipeline"
	"github.com/mcp-platform/manager/internal/release"
	runtimeagent "github.com/mcp-platform/manager/internal/runtime/agent"
	kuberuntime "github.com/mcp-platform/manager/internal/runtime/kubernetes"
	"github.com/mcp-platform/manager/internal/server"
	"github.com/mcp-platform/manager/internal/servicecatalog"
	mcpsource "github.com/mcp-platform/manager/internal/source"
	sourcecatalog "github.com/mcp-platform/manager/internal/source/catalog"
	"github.com/mcp-platform/manager/internal/source/sshkeys"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
	resourcestore "github.com/mcp-platform/manager/internal/storage/resources"
	"github.com/mcp-platform/manager/internal/toolpublication"
)

// version is reported by the management API's health endpoint.
const version = "0.1.0"

// shutdownTimeout bounds the graceful shutdown of the listener and the control
// plane, matching the Node.js shutdown budget.
const shutdownTimeout = 30 * time.Second

// Compile-time proof that the composed concrete types satisfy the ports the
// control plane, the build manager and the HTTP server declare. The catalog and
// the deployment manager are structural ports (declared in their consumer's
// package), so a signature drift would otherwise only show up at run time.
var (
	_ deploy.CatalogLookup         = (*sourcecatalog.Service)(nil)
	_ build.CatalogLookup          = (*sourcecatalog.Service)(nil)
	_ pipeline.Builds              = (*build.Manager)(nil)
	_ gatewaypublish.SnapshotStore = (*bootstrap.FileSnapshotStore)(nil)
	_ server.SnapshotSource        = (*gatewaypublish.Publisher)(nil)
	_ server.APIHandler            = (*adminapi.API)(nil)
	_ server.LearnedResourceStore  = (*resourcestore.Store)(nil)
	_ build.Executor               = buildExecutorAdapter{}
	_ runtimeagent.BuildExecutor   = runtimeControlBuildExecutor{}
	_ pipeline.Deployments         = pipelineDeploymentsAdapter{}
)

// Run composes the Manager and serves until ctx is canceled.
func Run(ctx context.Context, logger *slog.Logger) (runErr error) {
	ctx, cancelRun := context.WithCancelCause(ctx)
	defer cancelRun(nil)
	config, err := bootstrap.Load()
	if err != nil {
		return err
	}

	// State: the database (when configured), the platform configuration store,
	// the audit store and the learned-resource table, plus the resolved hosting
	// mode every later decision reads.
	state, err := bootstrap.Initialize(ctx, bootstrap.StateOptions{
		Config: config,
		// DATA_BACKEND=postgres without DATABASE_URL is a configuration error,
		// exactly like the Node.js `throw` in initializeManagerState.
		RequireDatabase: config.DataBackend == "postgres",
	})
	if err != nil {
		return err
	}
	closeState := state.Close
	defer func() { runErr = errors.Join(runErr, closeState()) }()
	stopOwnershipWatch := context.AfterFunc(state.Context(), func() {
		cancelRun(context.Cause(state.Context()))
	})
	defer stopOwnershipWatch()

	hosting := state.Hosting
	if config.RepositoriesFile != "" && !hosting.Capabilities.Repositories {
		return fmt.Errorf("MCP_REPOSITORIES_FILE requires Git repository hosting mode")
	}
	logger.Info("[mode] hosting", "mode", hosting.Mode, "detectedBy", hosting.DetectedBy,
		"capabilities", hosting.Capabilities)

	if report := bootstrap.ValidateDependencies(ctx, config, hosting); !report.OK {
		logger.Warn("[startup] required dependencies are unavailable; continuing in a reduced mode",
			"dependencies", report.Dependencies)
	}

	// The state-document backend: PostgreSQL when a pool exists, JSON files
	// under MCP_DATA_DIR otherwise.
	backend := bootstrap.NewStoreBackend(state.Pool(), config)
	if state.Database != nil {
		logger.Info("[db] postgres state backend ready", "snapshotTable", config.GatewaySnapshotTable)
	} else {
		logger.Info("[db] json state backend", "dataDir", config.DataDir)
	}

	// Gateway control: builds the route snapshot the Gateway data plane polls,
	// and keeps the revision across restarts.
	var snapshots gatewaypublish.SnapshotStore
	if state.Database != nil {
		snapshots = gatewaypublish.NewPGSnapshotStore(state.Database.Pool, config.GatewaySnapshotTable)
	} else {
		snapshots = bootstrap.NewFileSnapshotStore(config.GatewaySnapshotPath)
	}
	gateway := gatewaypublish.NewPublisher(snapshots)

	// Registry: the Manager observes capabilities through the Gateway and never
	// dials a downstream MCP endpoint itself.
	registry := mcpregistry.New(mcpregistry.Options{
		GatewayBaseURL:  config.GatewayInternalURL,
		BearerToken:     configvalue.FirstNonEmpty(config.ManagerGatewayToken, config.ControlToken),
		ControlToken:    config.ControlToken,
		ApplyTimeout:    config.GatewayApplyTimeout,
		RevisionTargets: gatewaynodes.RevisionTargets(config.RuntimeProvider, config.GatewayInternalURL),
	})

	// State documents shared by every hosting mode.
	serviceCatalog := servicecatalog.New(bootstrap.Store(backend, "services.json",
		[]docstore.Table{{Table: "mcp_platform.service_catalog", MapKey: "Services"}},
		servicecatalog.CreateDefault, servicecatalog.NormalizeDocument))
	publications := toolpublication.New(bootstrap.Store(backend, "tool-publications.json",
		[]docstore.Table{{Table: "mcp_platform.tool_publications", MapKey: "Publications"}},
		toolpublication.CreateDefault, toolpublication.NormalizeDocument))
	releases := release.New(bootstrap.Store(backend, "release-versions.json",
		[]docstore.Table{{Table: "mcp_platform.release_versions", MapKey: "Versions"}},
		release.CreateDefault, release.NormalizeDocument))
	localRuntime := localprocess.NewConfigStore(bootstrap.Store(backend, "local-runtime-configs.json",
		[]docstore.Table{{Table: "mcp_platform.local_runtime_config", MapKey: "Services"}},
		localprocess.DefaultConfig, localprocess.NormalizeConfig))
	authorizations := authorization.New(bootstrap.Store(backend, "authorization-codes.json",
		[]docstore.Table{{Table: "mcp_platform.authorization_codes", MapKey: "Codes"}},
		authorization.CreateDefault, authorization.NormalizeDocument))
	if err := authorizations.Load(ctx); err != nil {
		return fmt.Errorf("load model authorization codes: %w", err)
	}

	// Local source hosting: the supervisor, the discovery that feeds it and the
	// registration of what it publishes. Only a local deployment gets one; a git
	// deployment leaves it nil and the plane tolerates that.
	var localSources *localhosting.Host
	if hosting.LocalSourcesEnabled {
		supervisor := localprocess.NewSupervisor(localprocess.Options{
			Root:         filepath.Join(config.DataDir, "local-processes"),
			StartTimeout: config.LocalProcessStartTimeout,
		})
		localSources = localhosting.New(localhosting.Options{
			Directory:     config.McpSourcesDir,
			WatchInterval: config.LocalWatchPollInterval,
			Watch: mcpsource.LocalWatchOptions{
				Ignore: config.LocalWatchIgnore, Extensions: config.LocalWatchExtensions, Files: config.LocalWatchFiles,
			},
			Supervisor:     supervisor,
			Registry:       registry,
			Config:         state.ConfigStore,
			Overrides:      localRuntime,
			Publish:        nil, // wired after the plane exists
			RefreshCatalog: nil,
		})
	}

	planeOptions := control.Options{
		Config:         state.ConfigStore,
		LocalSources:   localSources,
		Registry:       registry,
		Gateway:        gateway,
		Audit:          state.AuditStore,
		Learned:        state.LearnedResources,
		ServiceCatalog: serviceCatalog,
		Publications:   publications,
		Releases:       releases,
		LocalRuntime:   localRuntime,
		Hosting:        hosting,
		PlatformRoot:   config.PlatformRoot,
		// Resolved once, here at the composition root, and handed to both
		// consumers: the runtime driver that generates each MCP's HPA, and the
		// route publisher that tells the Gateway what target to size its
		// admission ceiling against. Neither reads the environment itself, so
		// the two cannot disagree.
		AutoscalingDefaults: kuberuntime.PlatformAutoscalingDefaults(),
	}

	// The Runtime Agent's control endpoint always exists, so a Runtime Agent
	// gets a clear "not configured" answer rather than a 404 in a hosting mode
	// that has no managed runtime.
	runtimeControlOptions := runtimeagent.Options{
		Token:     config.InternalServiceToken,
		Namespace: config.KubeNamespace,
	}

	// The repository / build / deploy plane only exists in git hosting mode; a
	// pure local deployment leaves every one of these fields nil and the control
	// plane tolerates that.
	if hosting.Capabilities.Repositories {
		// With a database the private keys live in PostgreSQL and the files are
		// only a mirror for ssh/git, so a repository's deploy key survives a lost
		// or ephemeral data volume — the case where a Git host's pasted key would
		// otherwise stop authenticating.
		sshKeys := sshkeys.New(sshkeys.Options{
			Root: config.SSHKeyDirectory,
			Pool: state.Pool(),
		})
		catalogService := sourcecatalog.New(sourcecatalog.Options{
			Root:     filepath.Join(config.DataDir, "checkouts"),
			Declared: config.RepositoriesFile != "",
			// The credential chain: the repository's own deploy key first, then
			// MCP_GIT_SSH_SECRET, then the platform-managed key. Without this the
			// key the Console generates and the operator pastes into the Git host
			// was never used, and git fell back to the shared secret.
			SSHKeys: sshKeys,
			Store: bootstrap.Store(backend, "catalog.json", []docstore.Table{
				// The catalog document keeps the repository specs and their
				// scanned checkouts in two collections; the schema provides one
				// entity table for each. Table and collection names match the
				// Node.js implementation so both read the same rows.
				{Table: "mcp_platform.catalog_repositories", MapKey: "Repositories"},
				{Table: "mcp_platform.catalog_checkouts", MapKey: "Checkouts"},
			}, sourcecatalog.DefaultDocument, sourcecatalog.NormalizeDocument),
		})
		if config.RepositoriesFile != "" {
			file, err := sourcecatalog.ReadRepositoryFile(config.RepositoriesFile)
			if err != nil {
				return err
			}
			if err := catalogService.ApplyDeclared(ctx, file.Repositories); err != nil {
				return fmt.Errorf("apply repositories file: %w", err)
			}
			if err := catalogService.Sync(ctx, nil); err != nil {
				return fmt.Errorf("sync declared repositories: %w", err)
			}
		}

		driver, err := newRuntimeDriver(config)
		if err != nil {
			return err
		}
		deployments := deploy.New(deploy.Options{
			Store: bootstrap.Store(backend, "deployments.json",
				[]docstore.Table{{Table: "mcp_platform.deployments", MapKey: "Deployments"}},
				deploy.DefaultDocument, deploy.NormalizeDocument),
			Driver:          driver,
			Catalog:         catalogService,
			Network:         config.McpInternalNetwork,
			DriverNamespace: driverNamespace(driver, config),
			LogDirectory:    filepath.Join(config.DataDir, "deploy-logs"),
		})

		executor := buildkit.New(buildkit.Options{
			Builder: config.ImageBuilder,
			// BUILDKIT_ADDRESS: the buildkitd endpoint. In Kubernetes the chart
			// deploys buildkitd and points this at its Service; the executor speaks
			// the BuildKit gateway protocol to it directly, so there is no builder
			// object to create — Builder above is only the label the Settings page
			// shows.
			Address: config.BuildkitAddress,
		})
		builds := build.New(build.Options{
			Store: bootstrap.Store(backend, "builds.json",
				[]docstore.Table{{Table: "mcp_platform.builds", MapKey: "Jobs"}},
				build.DefaultDocument, build.NormalizeDocument),
			Catalog:      catalogService,
			LogDirectory: filepath.Join(config.DataDir, "build-logs"),
			Builder:      config.ImageBuilder,
			Executor:     buildExecutorAdapter{executor: executor, catalog: catalogService, logger: logger},
			Concurrency:  config.BuildConcurrency,
		})
		pipelines := pipeline.New(pipeline.Options{
			Store: bootstrap.Store(backend, "pipelines.json",
				[]docstore.Table{{Table: "mcp_platform.pipelines", MapKey: "Pipelines"}},
				pipeline.DefaultDocument, pipeline.NormalizeDocument),
			Builds:      builds,
			Deployments: pipelineDeploymentsAdapter{manager: deployments},
			Concurrency: config.BuildConcurrency,
		})

		planeOptions.Catalog = catalogService
		planeOptions.SSHKeys = sshKeys
		planeOptions.Deployments = deployments
		planeOptions.Builds = builds
		planeOptions.Pipelines = pipelines
		planeOptions.Conformance = mcpchecks.NewConformanceRunner()

		runtimeControlOptions.Driver = driver
		runtimeControlOptions.Builder = runtimeControlBuildExecutor{
			executor: executor,
			catalog:  catalogService,
			logger:   logger,
		}
	}

	plane := control.New(planeOptions)
	cleanup := newControlCleanup(plane.Close, state.Close)
	if localSources != nil {
		cleanup.closeLocal = func() { localSources.Stop(context.Background()) }
	}
	closeState = func() error {
		cancelRun(nil)
		closeCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := cleanup.Close(closeCtx); err != nil {
			logger.Error("control plane cleanup failed", "error", err)
			return err
		}
		return nil
	}
	if err := plane.Prepare(ctx); err != nil {
		return fmt.Errorf("initialize the control plane: %w", err)
	}
	api := adminapi.New(adminapi.Options{Plane: plane, Authorization: authorizations, ManagementMCPEnabled: config.ManagementMCPEnabled, ManagementMCPWriteEnabled: config.ManagementMCPWriteEnabled, Audit: state.AuditStore, Logger: logger, Version: version})

	runtimeControl := runtimeagent.New(runtimeControlOptions)

	// A nil *resourcestore.Store must stay a nil interface, or the
	// endpoint would answer "configured" and then dereference a nil pool.
	var learned server.LearnedResourceStore
	if state.LearnedResources != nil {
		learned = state.LearnedResources
	}

	httpServer := server.New(server.Options{
		Config:         config,
		Plane:          plane,
		API:            api,
		ManagementMCP:  managementmcp.New(managementmcp.Options{Enabled: config.ManagementMCPEnabled, WriteEnabled: config.ManagementMCPWriteEnabled, Authorization: authorizations, Executor: api}),
		RuntimeControl: runtimeControl,
		Gateway:        gateway,
		Learned:        learned,
		Logger:         logger,
	})
	cleanup.closeHTTP = httpServer.Close
	if err := httpServer.Start(ctx); err != nil {
		return err
	}
	// Start() creates the listener synchronously and returns only once it
	// succeeded, so config.Port is now the port this process actually holds —
	// including the ports.Select fallback Load() applied. The
	// `healthcheck` subcommand is a separate process that cannot ask this one, so
	// the port is published for it (best-effort: see bootstrap.PublishBoundPort).
	bootstrap.PublishBoundPort(config.DataDir, config.Port, logger)
	stopRepositoryRefresh := sync.OnceFunc(startRepositoryRefresh(ctx, plane, logger))
	defer stopRepositoryRefresh()

	// The source host publishes through the plane, which only exists now, and it
	// refreshes the derived catalog the same way the API does after a change.
	stopLocalSources := func() {}
	if localSources != nil {
		stopLocalSources = sync.OnceFunc(startLocalSources(ctx, plane, localSources, logger))
	}
	defer stopLocalSources()

	// On Kubernetes the replica set changes without any Manager action (an HPA
	// scales, a node drains, a Pod is replaced), so a publish-triggered refresh
	// alone would leave the Gateway routing to Pods that are already gone. The
	// tick exists precisely to observe a change nothing triggered.
	stopTopologyRefresh := sync.OnceFunc(startTopologyRefresh(ctx, plane, config, logger, runtimeControlOptions.Driver))
	defer stopTopologyRefresh()

	// The catalog is derived from the Gateway registry, so it has to be rebuilt
	// when a Gateway joins, reloads or leaves — not only when a publish happens
	// to trigger one.
	stopCatalogSync := sync.OnceFunc(startCatalogSync(ctx, plane.Reconcile, registry, logger))
	defer stopCatalogSync()

	cleanup.recovery = startRuntimeRecovery(ctx, plane.Restore)

	select {
	case <-ctx.Done():
		if cause := context.Cause(ctx); errors.Is(cause, ownership.ErrLost) {
			runErr = cause
			logger.Error("state ownership lost; stopping Manager", "error", cause)
		} else {
			logger.Info("shutdown signal received", "reason", ctx.Err())
		}
	case err := <-httpServer.ServeErrors():
		runErr = fmt.Errorf("manager HTTP server stopped: %w", err)
	case err := <-cleanup.recovery.failures:
		runErr = fmt.Errorf("restore the control plane: %w", err)
	}
	cancelRun(nil)
	plane.StopWork()
	stopRepositoryRefresh()
	stopTopologyRefresh()
	stopCatalogSync()
	stopLocalSources()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := httpServer.Close(shutdownCtx); err != nil {
		logger.Error("HTTP server shutdown failed", "error", err)
		runErr = errors.Join(runErr, err)
	}
	if err := cleanup.Close(shutdownCtx); err != nil {
		logger.Error("control plane shutdown failed", "error", err)
		runErr = errors.Join(runErr, err)
	}
	logger.Info("manager stopped")
	return runErr
}
