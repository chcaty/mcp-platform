package registry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"sync"
	"time"
)

const sessionCleanupTimeout = 5 * time.Second

// Unchanged replicas keep their negotiated sessions, including asynchronous
// Tasks. Failed connections are retried rather than reused.
func reusableConnection(old *serverEntry, config RouteConfig, podID, url string) *podConn {
	if old == nil {
		return nil
	}
	previous, next := old.snapshot.Config, config
	previous.Pods, next.Pods = nil, nil
	// Presentation and scaling policy changes do not alter the MCP handshake.
	previous.DisplayName, next.DisplayName = "", ""
	previous.Autoscaling, next.Autoscaling = nil, nil
	previous.Expose, next.Expose = false, false
	if !reflect.DeepEqual(previous, next) {
		return nil
	}
	conn := old.connections[podID]
	if conn == nil || conn.url != url || !conn.status.Alive() {
		return nil
	}
	conn.mu.RLock()
	defer conn.mu.RUnlock()
	if conn.retired || conn.recoveryErr != nil {
		return nil
	}
	return conn
}

// beginExchange gates captured references after retirement. This counter is
// deliberately independent of the routing/load-balancing inFlight counter.
func (c *podConn) beginExchange(cancel context.CancelFunc) (func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.retired {
		return nil, errors.New("downstream connection retired")
	}
	if len(c.active) == 0 {
		c.idle = make(chan struct{})
	}
	if c.active == nil {
		c.active = make(map[uint64]context.CancelFunc)
	}
	c.nextExchange++
	id := c.nextExchange
	c.active[id] = cancel
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.active, id)
		if len(c.active) == 0 {
			close(c.idle)
		}
	}, nil
}

func (r *Registry) retireConnections(ctx context.Context, old *serverEntry, retained map[string]*podConn) {
	if old == nil {
		return
	}
	var group sync.WaitGroup
	// Each replica has a bounded cleanup; no HTTP I/O holds the registry lock.
	for id, conn := range old.connections {
		if retained[id] == conn {
			continue
		}
		if conn.owners.Add(-1) > 0 {
			continue
		}
		group.Add(1)
		go func() {
			defer group.Done()
			conn.retire(ctx, old.snapshot.Config)
		}()
	}
	group.Wait()
}

func (c *podConn) retire(ctx context.Context, config RouteConfig) {
	c.mu.Lock()
	if c.retired {
		c.mu.Unlock()
		return
	}
	c.retired = true
	idle, active := c.idle, len(c.active)
	c.mu.Unlock()
	if active > 0 {
		timer := time.NewTimer(sessionCleanupTimeout)
		select {
		case <-idle:
		case <-ctx.Done():
			c.cancelExchanges()
		case <-timer.C:
			c.cancelExchanges()
			// The normal exchange timeout also bounds peers that ignore cancellation.
		}
		timer.Stop()
	}
	if err := c.deleteSession(ctx, config); err != nil {
		slog.Warn("could not terminate downstream session", "server", serverIDOf(config), "pod", c.podID, "error", err)
	}
}

func (c *podConn) cancelExchanges() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, cancel := range c.active {
		cancel()
	}
}

func (c *podConn) deleteSession(ctx context.Context, config RouteConfig) error {
	session := c.sessionID()
	if session == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, sessionCleanupTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.url, nil)
	if err != nil {
		return err
	}
	if err := setDownstreamHeaders(req, config); err != nil {
		return err
	}
	req.Header.Set("Mcp-Session-Id", session)
	if protocol := c.protocolSnapshot(); protocol != nil {
		req.Header.Set("Mcp-Protocol-Version", protocol.NegotiatedVersion)
	}
	response, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	// Session termination is optional; 405 is a valid refusal and 404 means
	// the session has already expired. Neither should block topology changes.
	if response.StatusCode >= 200 && response.StatusCode < 300 || response.StatusCode == 404 || response.StatusCode == 405 {
		return nil
	}
	return fmt.Errorf("terminate session: HTTP %d", response.StatusCode)
}
