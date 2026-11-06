// Package server implements the Manager HTTP server: the listener, the
// /internal control endpoints, and the delegation of /api and /health to the
// control API and of the Console to the embedded web application.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/bootstrap"
	"github.com/mcp-platform/manager/internal/control"
)

// consoleTokenHeader is the admission credential the Console reverse proxy
// injects for /api/*. Mirrors `x-mcp-console-token` in the removed apps/manager/src/server.ts.
const consoleTokenHeader = "X-MCP-Console-Token"

// internalRegistryPrefix owns the internal service-registration endpoint.
const internalRegistryPrefix = "/internal/registry/servers/"

// runtimeControlPrefix owns the Runtime Agent control protocol.
const runtimeControlPrefix = "/internal/runtime-control"

// SnapshotSource is the gateway snapshot surface the internal polling and SSE
// endpoints need. *gatewaycontrol.Publisher satisfies it.
type SnapshotSource interface {
	// Current returns the latest published snapshot, or nil.
	Current() *contracts.GatewaySnapshot
	// SnapshotAndWatch returns the current snapshot together with the channel
	// the next publish closes, read atomically so a publish cannot land between
	// the two and go unnoticed. See the SSE handler.
	SnapshotAndWatch() (*contracts.GatewaySnapshot, <-chan struct{})
}

// LearnedResourceStore is the dynamic-resource routing table surface
// /internal/learned-resources needs. *resources.Store satisfies it.
type LearnedResourceStore interface {
	// Remember records ownership of each pushed resource key.
	Remember(ctx context.Context, entries []contracts.LearnedResourceEntry) error
	// Owners returns the live server ids that own a resource key.
	Targets(ctx context.Context, key string) ([]contracts.LearnedResourceOwner, error)
}

// APIHandler is the management API surface /api and /health are delegated to.
// *adminapi.API satisfies it.
type APIHandler interface {
	// Handler returns the API's HTTP handler, which owns its own 404.
	Handler() http.Handler
}

// Options are the composed pieces the Manager HTTP server needs. Only Config is
// strictly required: a reduced deployment may leave the control API or the
// runtime control endpoint out, and the server answers 503 for the paths that
// would have been served by the missing piece.
type Options struct {
	// Config is the resolved bootstrap configuration.
	Config *bootstrap.Config
	// Plane is the composed application core.
	Plane *control.Plane
	// API serves /api/* and /health.
	API APIHandler
	// ManagementMCP is the separately authenticated model management endpoint.
	ManagementMCP http.Handler
	// RuntimeControl serves /internal/runtime-control/*.
	RuntimeControl http.Handler
	// Gateway is the in-process snapshot store behind /internal/snapshot.
	Gateway SnapshotSource
	// Learned is the shared dynamic-resource routing table.
	Learned LearnedResourceStore
	// Logger receives request diagnostics; defaults to slog.Default.
	Logger *slog.Logger
}

// Server is the Manager HTTP server.
type Server struct {
	config         *bootstrap.Config
	plane          *control.Plane
	api            APIHandler
	managementMCP  http.Handler
	runtimeControl http.Handler
	gateway        SnapshotSource
	learned        LearnedResourceStore
	logger         *slog.Logger

	handler http.Handler

	mu       sync.Mutex
	server   *http.Server
	serveErr chan error
}

// New creates a Manager server from the composed pieces.
func New(options Options) *Server {
	config := options.Config
	if config == nil {
		config = &bootstrap.Config{}
	}
	logger := options.Logger
	if logger == nil {
		logger = slog.Default()
	}
	server := &Server{
		config:         config,
		plane:          options.Plane,
		api:            options.API,
		managementMCP:  options.ManagementMCP,
		runtimeControl: options.RuntimeControl,
		gateway:        options.Gateway,
		learned:        options.Learned,
		logger:         logger,
	}
	server.handler = server.buildHandler()
	return server
}

// Handler returns the routed HTTP handler. It is exported so tests and embedded
// deployments can exercise the routing without binding a port.
func (s *Server) Handler() http.Handler { return s.handler }

// Start binds the listener and begins serving in the background.
//
// The listener is created synchronously so a port that is already taken is
// reported to the caller instead of being logged from a goroutine, matching the
// Node.js `server.on("error")` behaviour.
func (s *Server) Start(ctx context.Context) error {
	address := s.address()
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", address, err)
	}

	httpServer := &http.Server{
		Handler:      s.handler,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 10 * time.Minute,
		IdleTimeout:  120 * time.Second,
		BaseContext:  func(net.Listener) context.Context { return ctx },
	}

	s.mu.Lock()
	s.server = httpServer
	s.serveErr = make(chan error, 1)
	s.mu.Unlock()

	s.logger.Info("Manager listening", "addr", address, "baseUrl", s.config.BaseURL)
	go func() {
		if err := httpServer.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.logger.Error("HTTP server error", "error", err)
			s.serveErr <- err
		}
	}()
	return nil
}

// ServeErrors reports an unexpected listener failure to the application loop.
func (s *Server) ServeErrors() <-chan error { return s.serveErr }

// Close gracefully shuts the listener down, bounded by ctx.
func (s *Server) Close(ctx context.Context) error {
	s.mu.Lock()
	httpServer := s.server
	s.mu.Unlock()
	if httpServer == nil {
		return nil
	}
	if err := httpServer.Shutdown(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	if s.server == httpServer {
		s.server = nil
	}
	s.mu.Unlock()
	return nil
}

// address is the host:port the Manager binds to.
func (s *Server) address() string {
	host := strings.TrimSpace(s.config.ManagerHost)
	if host == "" {
		host = "127.0.0.1"
	}
	port := s.config.Port
	if port <= 0 {
		port = 8080
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}
