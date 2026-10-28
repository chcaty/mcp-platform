package node

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/mcp-platform/contracts"
)

// Start begins serving on the configured port.
func (n *Node) Start(ctx context.Context) error {
	select {
	case n.closeGate <- struct{}{}:
		defer func() { <-n.closeGate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if n.closed {
		return errors.New("Gateway is shutting down")
	}
	if n.startAttempted {
		return errors.New("Gateway is already started")
	}
	n.startAttempted = true
	controlCtx, controlCancel := context.WithCancel(ctx)
	started := false
	defer func() {
		if !started {
			controlCancel()
		}
	}()
	// Defaults are only the bootstrap: a restored or streamed snapshot must
	// replace them, never be overwritten by startup after subscription begins.
	n.mu.Lock()
	if n.closing {
		n.mu.Unlock()
		return errors.New("Gateway is shutting down")
	}
	// Close cancels initialization before waiting for closeGate. Register under
	// the same lock as closing so neither side can miss the other's transition.
	n.controlCancel = controlCancel
	if err := n.buildAuthenticator(nil); err != nil {
		n.mu.Unlock()
		return fmt.Errorf("build authenticator: %w", err)
	}
	n.gatewayHandler = n.buildGatewayHandler()
	n.mu.Unlock()
	listener, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", n.cfg.Port))
	if err != nil {
		return fmt.Errorf("listen for Gateway: %w", err)
	}
	defer func() {
		if !started {
			_ = listener.Close()
		}
	}()

	// Create HTTP server.
	// Stop background work on parent cancellation, while allowing HTTP requests
	// to finish during Close's grace period. A deadline forces their cancellation.
	requestContext, requestCancel := context.WithCancel(context.WithoutCancel(ctx))
	n.requestCancel = requestCancel
	addr := fmt.Sprintf("0.0.0.0:%d", n.cfg.Port)
	n.server = &http.Server{
		Addr:         addr,
		Handler:      n.handler(),
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 10 * time.Minute, // MCP calls can be long-running
		IdleTimeout:  120 * time.Second,
		BaseContext:  func(_ net.Listener) context.Context { return requestContext },
	}
	httpServer := n.server
	defer func() {
		if !started {
			requestCancel()
			_ = httpServer.Close()
		}
	}()
	n.serveErr = make(chan error, 1)
	// Serve liveness before LKG connection attempts. Readiness still depends on
	// a complete policy generation, and Start preserves synchronous LKG loading.
	go func() {
		if err := httpServer.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("HTTP server error", "error", err)
			n.serveErr <- err
		}
	}()
	if err := n.controlClient.Start(controlCtx, func(doc *contracts.RoutesDocument) error { return n.applySnapshotContext(controlCtx, doc) }); err != nil {
		return fmt.Errorf("start control client: %w", err)
	}
	if err := controlCtx.Err(); err != nil {
		return err
	}

	n.startOrphanSweep(controlCtx)

	n.startMaintenance(controlCtx)
	if err := controlCtx.Err(); err != nil {
		return err
	}
	started = true

	slog.Info("MCP gateway listening", "addr", addr, "control", n.cfg.ControlAddress)

	return nil
}

// ServeErrors reports an unexpected listener failure to the process loop.
func (n *Node) ServeErrors() <-chan error { return n.serveErr }
