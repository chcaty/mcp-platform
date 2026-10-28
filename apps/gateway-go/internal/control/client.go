// Package control implements the Gateway's snapshot subscription client.
//
// It restores a last-known-good snapshot before subscribing to Manager updates
// through Server-Sent Events, with polling fallback when the stream fails.
package control

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/httpclient"
)

// Client subscribes to route snapshot updates from the Manager.
type Client struct {
	httpClient       *http.Client
	baseURL          string
	token            string
	lkgPath          string
	instanceID       string
	pollInterval     time.Duration // fallback polling interval
	sseRetryInterval time.Duration

	revision             atomic.Int64
	desiredRevision      atomic.Int64
	lastContact          atomic.Int64
	policyConfirmed      atomic.Int64
	appliedWireChecksum  atomic.Value
	appliedTypedChecksum atomic.Value
	loadedSourceChecksum string
	pendingPolicy        atomic.Pointer[PolicyIdentity]
	appliedPolicy        atomic.Pointer[PolicyIdentity]
	confirmation         atomic.Pointer[policyEvidence]
	sseHeaderTimeout     time.Duration
	sseIdleTimeout       time.Duration

	lifecycleMu sync.Mutex
	cancel      context.CancelFunc
	done        chan struct{}
	// Startup owns resources while applying LKG, before the subscription loop.
	// The same completion covers both stages and permits only one start attempt.
	started bool
	closed  bool
}

// NewClient creates a snapshot subscription client.
func NewClient(address, lkgPath, instanceID, token string, pollInterval time.Duration) *Client {
	if instanceID == "" {
		instanceID = generateInstanceID()
	}
	if pollInterval <= 0 {
		pollInterval = 5 * time.Second
	}
	return &Client{
		httpClient:       httpclient.NewSameOrigin(),
		baseURL:          normalizeBaseURL(address),
		token:            token,
		lkgPath:          lkgPath,
		instanceID:       instanceID,
		pollInterval:     pollInterval,
		sseRetryInterval: 30 * time.Second,
		done:             make(chan struct{}),
		sseHeaderTimeout: 10 * time.Second,
		sseIdleTimeout:   45 * time.Second,
	}
}

// Start begins subscribing. onSnapshot is called for each new document.
func (c *Client) Start(ctx context.Context, onSnapshot func(doc *contracts.RoutesDocument) error) error {
	c.lifecycleMu.Lock()
	if c.closed || c.started {
		c.lifecycleMu.Unlock()
		return errors.New("control client is already started or closed")
	}
	if err := ctx.Err(); err != nil {
		c.lifecycleMu.Unlock()
		return err
	}
	ctx, c.cancel = context.WithCancel(ctx)
	c.started = true
	c.lifecycleMu.Unlock()
	loopStarted := false
	defer func() {
		if !loopStarted {
			close(c.done)
		}
	}()

	// Load LKG first so we have routes before the first update.
	if lkg, err := c.loadLKG(); err == nil && lkg != nil {
		c.desiredRevision.Store(lkg.Revision)
		policy := PolicyIdentity{Revision: lkg.Revision, ChecksumSHA256: c.loadedSourceChecksum, DocumentChecksumSHA256: lkg.ChecksumSHA256}
		if err := c.applyPolicy(policy, &lkg.Document, onSnapshot); err != nil {
			slog.Warn("failed to apply LKG snapshot", "error", err)
		} else {
			if err := ctx.Err(); err != nil {
				return err
			}
			c.appliedWireChecksum.Store(c.loadedSourceChecksum)
			c.appliedTypedChecksum.Store(lkg.ChecksumSHA256)
			c.revision.Store(lkg.Revision)
			slog.Info("applied LKG snapshot", "revision", lkg.Revision)
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	loopStarted = true
	go c.subscribeLoop(ctx, onSnapshot)
	return nil
}

// Close stops the subscription and waits for the loop to exit. It is safe to
// call on a client that was never started, and safe to call more than once.
func (c *Client) Close() {
	_ = c.CloseContext(context.Background())
}

// CloseContext requests cancellation and waits within the caller's deadline.
// A timed-out caller may wait again without releasing an in-use dependency.
func (c *Client) CloseContext(ctx context.Context) error {
	c.lifecycleMu.Lock()
	c.closed = true
	cancel, started := c.cancel, c.started
	c.lifecycleMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if started {
		select {
		case <-c.done:
			return nil
		default:
		}
		select {
		case <-c.done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// CurrentRevision returns the last successfully applied revision.
func (c *Client) CurrentRevision() int64 {
	return c.revision.Load()
}

// subscribeLoop tries SSE first; falls back to polling on any failure.
func (c *Client) subscribeLoop(ctx context.Context, onSnapshot func(*contracts.RoutesDocument) error) {
	defer close(c.done)

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		// A legacy restored file has no original wire-checksum proof. Fetch a
		// complete snapshot once; old-protocol heartbeats cannot prove its policy.
		if source, _ := c.appliedWireChecksum.Load().(string); source == "" && c.revision.Load() > 0 {
			if err := c.pollOnce(ctx, onSnapshot); err != nil {
				slog.Warn("could not confirm restored policy", "error", err)
			}
		}
		// Try SSE stream first.
		if err := c.streamSSE(ctx, onSnapshot); err != nil {
			if ctx.Err() != nil {
				return // shutting down
			}
			slog.Warn("SSE stream failed, falling back to polling", "error", err)
		}

		// Keep routes current through polling, then retry the push connection.
		retryAt := time.Now().Add(c.sseRetryInterval)
		for {
			select {
			case <-ctx.Done():
				return
			default:
			}

			if err := c.pollOnce(ctx, onSnapshot); err != nil {
				slog.Error("snapshot poll failed", "error", err)
			}
			if remaining := time.Until(retryAt); remaining <= 0 {
				break
			}

			select {
			case <-ctx.Done():
				return
			case <-time.After(min(c.pollInterval, time.Until(retryAt))):
			}
		}
	}
}

func normalizeBaseURL(raw string) string {
	raw = strings.TrimRight(raw, "/")
	if raw == "" {
		return "http://127.0.0.1:8080"
	}
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		return "http://" + raw
	}
	return raw
}

func (c *Client) snapshotURL(suffix string, since int64) string {
	return fmt.Sprintf("%s/internal/snapshot%s?since=%d&instance=%s",
		c.baseURL, suffix, since, url.QueryEscape(c.instanceID))
}

func generateInstanceID() string {
	hostname, _ := os.Hostname()
	if hostname != "" {
		return hostname
	}
	return fmt.Sprintf("gateway-%d", os.Getpid())
}
