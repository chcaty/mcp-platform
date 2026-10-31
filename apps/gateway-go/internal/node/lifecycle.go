package node

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// Close gracefully shuts down the node.
func (n *Node) Close(ctx context.Context) error {
	// Start holds closeGate through synchronous LKG application. Stop that work
	// before joining it, while keeping all resource retirement behind the gate.
	n.mu.Lock()
	if !n.closing {
		n.closing = true
		if n.taskListenStop != nil {
			close(n.taskListenStop)
		}
	}
	controlCancel := n.controlCancel
	n.mu.Unlock()
	if controlCancel != nil {
		controlCancel()
	}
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
	// These Close methods have no context. Keep their ownership in one cleanup
	// goroutine so a short caller deadline cannot block or close them twice.
	n.dependencies.start(n)
	select {
	case <-n.dependencies.done:
		n.closeErr = n.dependencies.err
		n.closed = true
		return errors.Join(shutdownErr, n.closeErr)
	case <-ctx.Done():
		return errors.Join(shutdownErr, ctx.Err())
	}
}

// Drain marks the replica unready while it keeps serving, then waits for the
// configured delay so endpoint removal can propagate before the listener
// closes. http.Server.Shutdown stops accepting connections immediately, so a
// request that reaches the pod between SIGTERM and endpoint removal would
// otherwise be reset; the pause trades a little termination latency for that
// window.
func (n *Node) Drain(ctx context.Context) {
	n.mu.Lock()
	n.draining = true
	n.mu.Unlock()
	delay := n.cfg.ShutdownDrain
	if delay <= 0 {
		return
	}
	slog.Info("draining before shutdown", "delay", delay)
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}
