// Package adminapi implements the Manager management HTTP API.
package adminapi

import (
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/mcp-platform/manager/internal/authorization"
	"github.com/mcp-platform/manager/internal/control"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	auditstore "github.com/mcp-platform/manager/internal/storage/audit"
)

// Options configures the HTTP API surface.
type Options struct {
	// Plane is the application core every handler talks to.
	Plane                     *control.Plane
	Authorization             *authorization.Service
	ManagementMCPEnabled      bool
	ManagementMCPWriteEnabled bool
	Audit                     *auditstore.Store
	// Logger receives request-scoped diagnostics. Defaults to slog.Default.
	Logger *slog.Logger
	// Version is reported by the health endpoint.
	Version string
}

// API serves the Manager's control HTTP API (the /api and /health
// surfaces). It is mounted by the HTTP server, which keeps ownership of the
// /internal endpoints and the embedded web application.
//
// The handler owns exactly two surfaces: `/health` and every path under
// `/api/`. The HTTP server must route only those paths here (see Handler) and
// keep serving `/internal/*`, the embedded web application and the non-API 404
// itself. An unmatched `/api/...` path is answered here with the Manager's
// `{"error":"Not found"}` 404.
type API struct {
	plane                     *control.Plane
	authorization             *authorization.Service
	managementMCPEnabled      bool
	managementMCPWriteEnabled bool
	audit                     *auditstore.Store
	logger                    *slog.Logger
	version                   string
	eventEpoch                string
	eventHeartbeat            time.Duration
	// Serialize credential binding checks with server mutation and deletion.
	secretMutationMu sync.Mutex
	route            *http.ServeMux
}

// New builds the control API handler set.
func New(options Options) *API {
	logger := options.Logger
	if logger == nil {
		logger = slog.Default()
	}
	api := &API{
		plane:                     options.Plane,
		authorization:             options.Authorization,
		managementMCPEnabled:      options.ManagementMCPEnabled,
		managementMCPWriteEnabled: options.ManagementMCPWriteEnabled,
		audit:                     options.Audit,
		logger:                    logger,
		version:                   options.Version,
		eventEpoch:                uuid.NewString(),
		eventHeartbeat:            20 * time.Second,
		route:                     http.NewServeMux(),
	}
	api.register()
	return api
}

// Handler returns the API handler for `/health` and `/api/*`.
//
// The returned handler only owns those two surfaces: mount it behind a path
// check (`r.URL.Path == "/health" || strings.HasPrefix(r.URL.Path, "/api/")`)
// or on a mux pattern that matches them, so the embedded web application and
// the `/internal/*` endpoints keep their own handlers. Non-streaming responses are JSON,
// including the 404 for an unknown `/api/...` path and the 405 for a known path
// used with the wrong method.
func (api *API) Handler() http.Handler {
	return api.apiRecover(api.apiRecoveryGuard(api.route))
}

// Plane exposes the composed application core.
func (api *API) Plane() *control.Plane { return api.plane }

// register wires the API routes. Implemented across the handler files in this package.
//
// The routes are registered as path patterns only; each handler dispatches on
// the request method itself so an unsupported method answers 405 with an Allow
// header instead of the ServeMux's plain-text default. Console entrypoint admission is enforced by server; model requests carry a
// separate scoped authorization context.
func (api *API) register() {
	// Health.
	api.route.HandleFunc("/health", api.apiHealth)

	// Unknown /api paths answer the Manager's JSON 404 instead of the
	// ServeMux's plain-text one. "/api" is registered too so the subtree
	// pattern cannot redirect it to "/api/".
	api.route.HandleFunc("/api", api.apiNotFound)
	api.route.HandleFunc("/api/", api.apiNotFound)

	// Console settings and model authorization codes.
	api.route.HandleFunc("/api/authorization-codes/status", api.apiAuthorizationStatus)
	api.route.HandleFunc("/api/authorization-codes", api.apiAuthorizationCodes)
	api.route.HandleFunc("/api/authorization-codes/{id}", api.apiAuthorizationCode)
	api.route.HandleFunc("/api/me", api.apiMe)
	api.route.HandleFunc("/api/settings/mode", api.apiSettingsMode)
	api.route.HandleFunc("/api/settings/infra-status", api.apiSettingsInfraStatus)
	api.route.HandleFunc("/api/settings/tool-metrics", api.apiSettingsToolMetrics)
	api.route.HandleFunc("/api/settings/ssh-public-key", api.apiSettingsSSHPublicKey)
	api.route.HandleFunc("/api/access-grants", api.apiAccessGrants)
	api.route.HandleFunc("/api/audit", api.apiAudit)
	api.route.HandleFunc("/api/external-servers", api.apiExternalServers)
	api.route.HandleFunc("/api/service-catalog", api.apiServiceCatalog)
	api.route.HandleFunc("/api/marketplace", api.apiMarketplace)
	api.route.HandleFunc("/api/marketplace/{id}", api.apiMarketplaceEntry)
	api.route.HandleFunc("/api/marketplace/{id}/release-check", api.apiReleaseCheck)
	api.route.HandleFunc("/api/marketplace/{id}/releases", api.apiReleases)
	api.route.HandleFunc("/api/marketplace/{id}/releases/{releaseId}/withdraw", api.apiReleaseWithdraw)

	// Servers.
	api.route.HandleFunc("/api/servers", api.apiServers)
	api.route.HandleFunc("/api/servers/{id}", api.apiServer)
	api.route.HandleFunc("/api/servers/{id}/authentication", api.apiServerAuthentication)
	api.route.HandleFunc("/api/servers/{id}/reload", api.apiServerReload)
	api.route.HandleFunc("/api/servers/{id}/check", api.apiServerCheck)
	api.route.HandleFunc("/api/servers/{id}/conformance", api.apiServerConformance)
	api.route.HandleFunc("/api/servers/{id}/origin", api.apiServerOrigin)
	api.route.HandleFunc("/api/servers/{id}/runtime-log", api.apiServerRuntimeLog)
	api.route.HandleFunc("/api/servers/{id}/local-runtime-config", api.apiServerLocalRuntimeConfig)

	// Repositories.
	api.route.HandleFunc("/api/repositories", api.apiRepositories)
	api.route.HandleFunc("/api/events/repositories", api.apiRepositoryEvents)
	api.route.HandleFunc("/api/repositories/{id}", api.apiRepository)
	api.route.HandleFunc("/api/repositories/{id}/sync", api.apiRepositorySync)
	api.route.HandleFunc("/api/repositories/{id}/runtime", api.apiRepositoryRuntime)
	api.route.HandleFunc("/api/repositories/{id}/ssh-key", api.apiRepositorySSHKey)

	// Builds.
	api.route.HandleFunc("/api/builds", api.apiBuilds)
	api.route.HandleFunc("/api/builds/{id}", api.apiBuild)
	api.route.HandleFunc("/api/builds/{id}/log", api.apiBuildLog)
	api.route.HandleFunc("/api/builds/{id}/retry", api.apiBuildRetry)
	api.route.HandleFunc("/api/builds/{id}/cancel", api.apiBuildCancel)

	// Deployments.
	api.route.HandleFunc("/api/deployments", api.apiDeployments)
	api.route.HandleFunc("/api/deployments/{id}", api.apiDeployment)
	api.route.HandleFunc("/api/deployments/{id}/rollback", api.apiDeploymentRollback)
	api.route.HandleFunc("/api/deployments/{id}/retry", api.apiDeploymentRetry)
	api.route.HandleFunc("/api/deployments/{id}/log", api.apiDeploymentLog)
	api.route.HandleFunc("/api/deployments/{id}/container-log", api.apiDeploymentContainerLog)

	// Pipelines.
	api.route.HandleFunc("/api/pipelines", api.apiPipelines)
	api.route.HandleFunc("/api/pipelines/{id}", api.apiPipeline)
	api.route.HandleFunc("/api/pipelines/{id}/retry", api.apiPipelineRetry)
	api.route.HandleFunc("/api/pipelines/{id}/cancel", api.apiPipelineCancel)

	// Tool publications.
	api.route.HandleFunc("/api/tool-publications", api.apiToolPublications)
	api.route.HandleFunc("/api/tool-publications/{id}", api.apiToolPublication)
	api.route.HandleFunc("/api/tool-publications/{id}/validate", api.apiToolPublicationValidate)
	api.route.HandleFunc("/api/tool-publications/{id}/publish", api.apiToolPublicationPublish)

	// Playground proxy.
	api.route.HandleFunc("/api/playground/{server}/tools/{tool}/call", api.apiPlaygroundToolCall)
	api.route.HandleFunc("/api/playground/{server}/resources/read", api.apiPlaygroundResourceRead)
	api.route.HandleFunc("/api/playground/{server}/prompts/{prompt}/get", api.apiPlaygroundPromptGet)
	api.route.HandleFunc("/api/platform/tools/"+mcpstate.PlatformCurrentUserToolName+"/call", api.apiPlatformCurrentUserCall)
}
