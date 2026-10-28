// Package adminapi implements the Manager management HTTP API.
package adminapi

import (
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/mcp-platform/manager/internal/accounts"
	"github.com/mcp-platform/manager/internal/control"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
	auditstore "github.com/mcp-platform/manager/internal/storage/audit"
)

// Options configures the HTTP API surface.
type Options struct {
	// Plane is the application core every handler talks to.
	Plane    *control.Plane
	Accounts *accounts.Service
	Audit    *auditstore.Store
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
	plane          *control.Plane
	accounts       *accounts.Service
	audit          *auditstore.Store
	logger         *slog.Logger
	version        string
	eventEpoch     string
	eventHeartbeat time.Duration
	// Serialize credential binding checks with server mutation and deletion.
	secretMutationMu sync.Mutex
	loginLimit       accounts.LoginLimiter
	route            *http.ServeMux
	routeAccess      map[string]apiRouteAccess
}

// New builds the control API handler set.
func New(options Options) *API {
	logger := options.Logger
	if logger == nil {
		logger = slog.Default()
	}
	api := &API{
		plane:          options.Plane,
		accounts:       options.Accounts,
		audit:          options.Audit,
		logger:         logger,
		version:        options.Version,
		eventEpoch:     uuid.NewString(),
		eventHeartbeat: 20 * time.Second,
		route:          http.NewServeMux(),
		routeAccess:    make(map[string]apiRouteAccess),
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
	return api.apiRecover(api.apiAuthenticate(api.apiRecoveryGuard(api.route)))
}

// Plane exposes the composed application core.
func (api *API) Plane() *control.Plane { return api.plane }

// register wires the API routes. Implemented across the handler files in this package.
//
// The routes are registered as path patterns only; each handler dispatches on
// the request method itself so an unsupported method answers 405 with an Allow
// header instead of the ServeMux's plain-text default. Every registration also
// declares its access policy for the outer management-account middleware.
func (api *API) register() {
	// Health.
	api.registerRoute(apiPublic, "/health", api.apiHealth)

	// Unknown /api paths answer the Manager's JSON 404 instead of the
	// ServeMux's plain-text one. "/api" is registered too so the subtree
	// pattern cannot redirect it to "/api/".
	api.registerRoute(apiSignedIn, "/api", api.apiNotFound)
	api.registerRoute(apiSignedIn, "/api/", api.apiNotFound)

	// Session / settings.
	api.registerRoute(apiPublic, "/api/auth/status", api.apiAuthStatus)
	api.registerRoute(apiPublic, "/api/auth/setup", api.apiAuthSetup)
	api.registerRoute(apiPublic, "/api/auth/login", api.apiAuthLogin)
	api.registerRoute(apiSignedIn, "/api/auth/logout", api.apiAuthLogout)
	api.registerRoute(apiAdmin, "/api/accounts", api.apiAccounts)
	api.registerRoute(apiAdmin, "/api/accounts/{id}", api.apiAccount)
	api.registerRoute(apiSignedIn, "/api/me", api.apiMe)
	api.registerRoute(apiSignedIn, "/api/settings/mode", api.apiSettingsMode)
	api.registerRoute(apiAdmin, "/api/settings/infra-status", api.apiSettingsInfraStatus)
	api.registerRoute(apiAdmin, "/api/settings/tool-metrics", api.apiSettingsToolMetrics)
	api.registerRoute(apiAdmin, "/api/settings/ssh-public-key", api.apiSettingsSSHPublicKey)
	api.registerRoute(apiAdmin, "/api/access-grants", api.apiAccessGrants)
	api.registerRoute(apiAdmin, "/api/audit", api.apiAudit)
	api.registerRoute(apiAdmin, "/api/external-servers", api.apiExternalServers)
	api.registerRoute(apiSignedIn, "/api/service-catalog", api.apiServiceCatalog)

	// Servers.
	api.registerRoute(apiSignedIn, "/api/servers", api.apiServers)
	api.registerRoute(apiScopedServer, "/api/servers/{id}", api.apiServer)
	api.registerRoute(apiScopedServer, "/api/servers/{id}/authentication", api.apiServerAuthentication)
	api.registerRoute(apiScopedServer, "/api/servers/{id}/reload", api.apiServerReload)
	api.registerRoute(apiScopedServer, "/api/servers/{id}/check", api.apiServerCheck)
	api.registerRoute(apiScopedServer, "/api/servers/{id}/conformance", api.apiServerConformance)
	api.registerRoute(apiScopedServer, "/api/servers/{id}/origin", api.apiServerOrigin)
	api.registerRoute(apiScopedServer, "/api/servers/{id}/runtime-log", api.apiServerRuntimeLog)
	api.registerRoute(apiScopedServer, "/api/servers/{id}/local-runtime-config", api.apiServerLocalRuntimeConfig)

	// Repositories.
	api.registerRoute(apiAdminOnWrite, "/api/repositories", api.apiRepositories)
	api.registerRoute(apiSignedIn, "/api/events/repositories", api.apiRepositoryEvents)
	api.registerRoute(apiAdminOnWrite, "/api/repositories/{id}", api.apiRepository)
	api.registerRoute(apiAdminOnWrite, "/api/repositories/{id}/sync", api.apiRepositorySync)
	api.registerRoute(apiSignedIn, "/api/repositories/{id}/runtime", api.apiRepositoryRuntime)
	api.registerRoute(apiAdmin, "/api/repositories/{id}/ssh-key", api.apiRepositorySSHKey)

	// Builds.
	api.registerRoute(apiSignedIn, "/api/builds", api.apiBuilds)
	api.registerRoute(apiSignedIn, "/api/builds/{id}", api.apiBuild)
	api.registerRoute(apiSignedIn, "/api/builds/{id}/log", api.apiBuildLog)
	api.registerRoute(apiSignedIn, "/api/builds/{id}/retry", api.apiBuildRetry)
	api.registerRoute(apiSignedIn, "/api/builds/{id}/cancel", api.apiBuildCancel)

	// Deployments.
	api.registerRoute(apiSignedIn, "/api/deployments", api.apiDeployments)
	api.registerRoute(apiSignedIn, "/api/deployments/{id}", api.apiDeployment)
	api.registerRoute(apiSignedIn, "/api/deployments/{id}/rollback", api.apiDeploymentRollback)
	api.registerRoute(apiSignedIn, "/api/deployments/{id}/retry", api.apiDeploymentRetry)
	api.registerRoute(apiSignedIn, "/api/deployments/{id}/log", api.apiDeploymentLog)
	api.registerRoute(apiSignedIn, "/api/deployments/{id}/container-log", api.apiDeploymentContainerLog)

	// Pipelines.
	api.registerRoute(apiSignedIn, "/api/pipelines", api.apiPipelines)
	api.registerRoute(apiSignedIn, "/api/pipelines/{id}", api.apiPipeline)
	api.registerRoute(apiSignedIn, "/api/pipelines/{id}/retry", api.apiPipelineRetry)
	api.registerRoute(apiSignedIn, "/api/pipelines/{id}/cancel", api.apiPipelineCancel)

	// Tool publications.
	api.registerRoute(apiAdmin, "/api/tool-publications", api.apiToolPublications)
	api.registerRoute(apiAdmin, "/api/tool-publications/{id}", api.apiToolPublication)
	api.registerRoute(apiAdmin, "/api/tool-publications/{id}/validate", api.apiToolPublicationValidate)
	api.registerRoute(apiAdmin, "/api/tool-publications/{id}/publish", api.apiToolPublicationPublish)

	// Playground proxy.
	api.registerRoute(apiScopedServer, "/api/playground/{server}/tools/{tool}/call", api.apiPlaygroundToolCall)
	api.registerRoute(apiScopedServer, "/api/playground/{server}/resources/read", api.apiPlaygroundResourceRead)
	api.registerRoute(apiScopedServer, "/api/playground/{server}/prompts/{prompt}/get", api.apiPlaygroundPromptGet)
	api.registerRoute(apiSignedIn, "/api/platform/tools/"+mcpstate.PlatformCurrentUserToolName+"/call", api.apiPlatformCurrentUserCall)
}
