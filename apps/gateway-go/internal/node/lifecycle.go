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
	if n.closed || n.closing {
		return errors.New("Gateway is shutting down")
	}
	if n.startAttempted {
		return errors.New("Gateway is already started")
	}
	n.startAttempted = true
	// Defaults are only the bootstrap: a restored or streamed snapshot must
	// replace them, never be overwritten by startup after subscription begins.
	n.mu.Lock()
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
	controlCtx, controlCancel := context.WithCancel(ctx)
	n.controlCancel = controlCancel
	if err := n.controlClient.Start(controlCtx, func(doc *contracts.RoutesDocument) error { return n.applySnapshotContext(controlCtx, doc) }); err != nil {
		controlCancel()
		_ = listener.Close()
		return fmt.Errorf("start control client: %w", err)
	}
	if err := ctx.Err(); err != nil {
		controlCancel()
		_ = listener.Close()
		return err
	}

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
	n.serveErr = make(chan error, 1)

	n.startOrphanSweep(ctx)

	n.startMaintenance(ctx)

	slog.Info("MCP gateway listening", "addr", addr, "control", n.cfg.ControlAddress)

	go func() {
		if err := n.server.Serve(listener); err != http.ErrServerClosed {
			slog.Error("HTTP server error", "error", err)
			n.serveErr <- err
		}
	}()

	return nil
}

// ServeErrors reports an unexpected listener failure to the process loop.
func (n *Node) ServeErrors() <-chan error { return n.serveErr }

// Close gracefully shuts down the node.
func (n *Node) Close(ctx context.Context) error {
	select {
	case n.closeGate <- struct{}{}:
		defer func() { <-n.closeGate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if n.closed {
		return n.closeErr
	}
	stopDeadline := context.AfterFunc(ctx, func() {
		if n.requestCancel != nil {
			n.requestCancel()
		}
		if n.server != nil {
			_ = n.server.Close()
		}
	})
	defer stopDeadline()
	n.mu.Lock()
	if !n.closing {
		n.closing = true
		if n.taskListenStop != nil {
			close(n.taskListenStop)
		}
	}
	n.mu.Unlock()
	if n.controlCancel != nil {
		n.controlCancel()
	}
	if err := n.stopMaintenance(ctx); err != nil {
		return err
	}
	if err := n.stopOrphanSweep(ctx); err != nil {
		return err
	}
	n.admissionCtrl.Close()
	if n.controlClient != nil {
		if err := n.controlClient.CloseContext(ctx); err != nil {
			return err
		}
	}
	// Keep downstream sessions and task dependencies alive until HTTP requests
	// have drained. The caller's deadline also bounds downstream cleanup.
	var shutdownErr error
	if n.server != nil {
		shutdownErr = n.server.Shutdown(ctx)
		if shutdownErr != nil {
			// Shutdown alone leaves active connections alive on timeout. Closing
			// them cancels their request contexts and the SDK exchanges they own.
			shutdownErr = errors.Join(shutdownErr, n.server.Close())
		}
	}
	if n.requestCancel != nil {
		n.requestCancel()
	}
	if err := n.closeGenerations(ctx); err != nil {
		// The caller may retry Close with a fresh deadline. Shared stores must
		// stay alive until every pinned request has released its generation.
		return errors.Join(shutdownErr, err)
	}
	cleanupErr := n.reg.CloseAllContext(ctx)
	if n.learned != nil {
		n.closeErr = errors.Join(n.closeErr, n.learned.Close())
	}
	if n.tasks != nil {
		n.closeErr = errors.Join(n.closeErr, n.tasks.Close())
	}
	n.closeErr = errors.Join(n.closeErr, n.auditWriter.Close())
	n.closed = true

	return errors.Join(shutdownErr, cleanupErr, n.closeErr)
}
