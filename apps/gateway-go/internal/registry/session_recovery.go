package registry

import (
	"context"
	"errors"
	"strings"
)

// SessionExpiredError means the peer explicitly rejected a negotiated session.
// It must not be confused with an ordinary endpoint-level HTTP 404.
type SessionExpiredError struct{ SessionID string }

func (*SessionExpiredError) Error() string { return "downstream MCP session expired" }

func (c *podConn) requestSession(ctx context.Context, method string) (string, error) {
	if method == "initialize" || method == "server/discover" {
		return "", nil
	}
	for {
		c.mu.RLock()
		wait, session := c.recoveryDone, c.sessionIDValue
		recoveryErr := c.recoveryErr
		c.mu.RUnlock()
		if wait == nil && session == "" && recoveryErr != nil {
			// A failed reinitialization cleared the old session. Reject locally
			// rather than send a sessionless request that cannot trigger recovery.
			return "", &SessionExpiredError{}
		}
		if wait == nil || method == "notifications/initialized" {
			return session, nil
		}
		if strings.HasPrefix(method, "tasks/") {
			return "", &SessionExpiredError{SessionID: session}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-wait:
		}
	}
}

func (r *Registry) recoverSession(ctx context.Context, conn *podConn, config RouteConfig, expired string) error {
	conn.mu.Lock()
	if conn.retired {
		conn.mu.Unlock()
		return errors.New("downstream connection retired")
	}
	if conn.sessionIDValue != expired && conn.sessionIDValue != "" {
		conn.mu.Unlock()
		return nil
	}
	if wait := conn.recoveryDone; wait != nil {
		conn.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wait:
			conn.mu.RLock()
			err := conn.recoveryErr
			conn.mu.RUnlock()
			return err
		}
	}
	done := make(chan struct{})
	conn.recoveryDone = done
	conn.sessionIDValue = ""
	conn.mu.Unlock()
	err := r.initializeMCP(ctx, conn, config)
	conn.mu.Lock()
	conn.recoveryErr = err
	conn.recoveryDone = nil
	close(done)
	conn.mu.Unlock()
	return err
}

func (r *Registry) requestWithRecovery(ctx context.Context, conn *podConn, config RouteConfig, options RawRequestOptions) ([]byte, error) {
	call := func() ([]byte, error) {
		version := ""
		if protocol := conn.protocolSnapshot(); protocol != nil {
			version = protocol.NegotiatedVersion
		}
		return r.exchange(ctx, conn, config, options.Method, frameParams(options.Params, version, options.ClientAcceptsTasks), options.ID, options.ToolSchema)
	}
	raw, err := call()
	var expired *SessionExpiredError
	if !errors.As(err, &expired) {
		return raw, err
	}
	if err := r.recoverSession(ctx, conn, config, expired.SessionID); err != nil {
		return nil, err
	}
	// A restored session does not resurrect session-scoped asynchronous tasks.
	// Never replay their lifecycle operations into a different session.
	if strings.HasPrefix(options.Method, "tasks/") {
		return nil, expired
	}
	return call() // At most one replay, only after an explicit session rejection.
}
