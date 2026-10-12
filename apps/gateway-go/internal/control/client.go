// Package control implements the Gateway's snapshot subscription client.
//
// Unlike the Node.js Gateway which polls GET /internal/snapshot every 5s,
// this Go implementation uses Server-Sent Events (SSE) for push-based updates.
// The Manager streams snapshot changes over a single long-lived connection,
// eliminating polling latency and reducing HTTP overhead. Falls back to
// polling automatically if the Manager does not support SSE.
package control

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/mcp-platform/contracts"
)

// Client subscribes to route snapshot updates from the Manager.
type Client struct {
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

	cancel context.CancelFunc
	done   chan struct{}
	// started records whether subscribeLoop is running. Close() waits on done,
	// and that channel is only closed by the loop, so without this guard Close()
	// on a client whose Start() never ran would block forever.
	started atomic.Bool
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
	ctx, c.cancel = context.WithCancel(ctx)

	// Load LKG first so we have routes before the first update.
	if lkg, err := c.loadLKG(); err == nil && lkg != nil {
		c.desiredRevision.Store(lkg.Revision)
		policy := PolicyIdentity{Revision: lkg.Revision, ChecksumSHA256: c.loadedSourceChecksum, DocumentChecksumSHA256: lkg.ChecksumSHA256}
		if err := c.applyPolicy(policy, &lkg.Document, onSnapshot); err != nil {
			slog.Warn("failed to apply LKG snapshot", "error", err)
		} else {
			c.appliedWireChecksum.Store(c.loadedSourceChecksum)
			c.appliedTypedChecksum.Store(lkg.ChecksumSHA256)
			c.revision.Store(lkg.Revision)
			slog.Info("applied LKG snapshot", "revision", lkg.Revision)
		}
	}

	c.started.Store(true)
	go c.subscribeLoop(ctx, onSnapshot)
	return nil
}

// Close stops the subscription and waits for the loop to exit. It is safe to
// call on a client that was never started, and safe to call more than once.
func (c *Client) Close() {
	if c.cancel != nil {
		c.cancel()
	}
	if c.started.Load() {
		<-c.done
		c.started.Store(false)
	}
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

// streamSSE connects to the Manager's SSE endpoint and processes events.
// Returns when the stream ends (server closed, network error, etc.).
func (c *Client) streamSSE(ctx context.Context, onSnapshot func(*contracts.RoutesDocument) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	watchdog := time.AfterFunc(c.sseHeaderTimeout, cancel)
	defer watchdog.Stop()
	since := c.revision.Load()
	if source, _ := c.appliedWireChecksum.Load().(string); source == "" {
		since = 0 // A transient full-fetch failure must not strand legacy proof on a quiet SSE stream.
	}
	url := fmt.Sprintf("%s/internal/snapshot/stream?since=%d&instance=%s",
		c.baseURL, since, c.instanceID)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("build SSE request: %w", err)
	}
	req.Header.Set("Accept", "text/event-stream")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := http.DefaultClient.Do(req)
	watchdog.Stop()
	if err != nil {
		return fmt.Errorf("SSE connect: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return fmt.Errorf("Manager does not support SSE (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("SSE endpoint returned %d", resp.StatusCode)
	}

	ct := resp.Header.Get("Content-Type")
	if !strings.Contains(ct, "text/event-stream") {
		return fmt.Errorf("unexpected content type: %s", ct)
	}

	slog.Info("SSE snapshot stream connected", "since", since)

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 1<<20), 16<<20)
	scanner.Split(scanSSELine)

	var eventType string
	var dataLines []string
	dataBytes := 0
	firstLine := true
	for {
		// Only waiting for wire data counts as idle; a slow apply callback does
		// not consume the heartbeat budget. Cancellation unblocks Body.Read.
		watchdog.Reset(c.sseIdleTimeout)
		scanned := scanner.Scan()
		watchdog.Stop()
		if !scanned {
			break
		}
		c.lastContact.Store(time.Now().UnixNano())
		line := scanner.Text()
		if firstLine {
			line = strings.TrimPrefix(line, "\ufeff")
			firstLine = false
		}

		if line == "" {
			// SSE dispatches only at a blank line; multiple data fields form one
			// payload with newlines between them.
			if len(dataLines) > 0 {
				data := strings.Join(dataLines, "\n")
				switch eventType {
				case "snapshot", "":
					if err := c.handleSnapshotData(data, onSnapshot); err != nil {
						slog.Error("failed to process SSE snapshot", "error", err)
					}
				case "ping":
					var confirmation struct {
						Revision int64  `json:"revision"`
						Checksum string `json:"checksumSha256"`
					}
					if json.Unmarshal([]byte(data), &confirmation) == nil {
						c.confirmAppliedPolicy(confirmation.Revision, confirmation.Checksum)
					}
				default:
					slog.Debug("unknown SSE event type", "type", eventType)
				}
			}
			eventType = ""
			dataLines = nil
			dataBytes = 0
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}

		if strings.HasPrefix(line, "event:") {
			eventType = strings.TrimSpace(line[6:])
			continue
		}

		if line == "data" || strings.HasPrefix(line, "data:") {
			data := ""
			if strings.HasPrefix(line, "data:") {
				data = line[5:]
			}
			if strings.HasPrefix(data, " ") {
				data = data[1:]
			}
			dataBytes += len(data) + 1
			if dataBytes > 16<<20 {
				return fmt.Errorf("SSE event exceeds 16 MiB")
			}
			dataLines = append(dataLines, data)
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("SSE read: %w", err)
	}
	return fmt.Errorf("SSE stream ended")
}

// scanSSELine accepts LF, CRLF and bare CR line endings. Scanner's default
// ScanLines does not split on bare CR, which is valid in event streams.
func scanSSELine(data []byte, atEOF bool) (int, []byte, error) {
	for i, b := range data {
		switch b {
		case '\n':
			return i + 1, data[:i], nil
		case '\r':
			if i+1 < len(data) && data[i+1] == '\n' {
				return i + 2, data[:i], nil
			}
			if i+1 < len(data) || atEOF {
				return i + 1, data[:i], nil
			}
			return 0, nil, nil
		}
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func (c *Client) handleSnapshotData(data string, onSnapshot func(*contracts.RoutesDocument) error) error {
	var snap contracts.GatewaySnapshot
	if err := json.Unmarshal([]byte(data), &snap); err != nil {
		return fmt.Errorf("decode snapshot: %w", err)
	}

	// The checksum is verified over the bytes the Manager published, not over the
	// decoded struct: the TypeScript Manager hashes the parsed JSON value, so an
	// explicit null or a field this build has no field for still contributes. The
	// call then rebases the snapshot onto the typed document, so the LKG file and
	// any later validation describe that same document.
	sourceChecksum := snap.ChecksumSHA256
	if err := contracts.ValidateReceivedSnapshot(&snap); err != nil {
		return fmt.Errorf("invalid snapshot: %w", err)
	}

	c.lastContact.Store(time.Now().UnixNano())
	c.desiredRevision.Store(max(c.desiredRevision.Load(), snap.Revision))
	current := c.revision.Load()
	if snap.Revision <= current {
		if snap.Revision == current {
			applied, _ := c.appliedWireChecksum.Load().(string)
			typed, _ := c.appliedTypedChecksum.Load().(string)
			if applied == "" && typed == snap.ChecksumSHA256 {
				// A legacy LKG lacks source proof. A fully validated matching document
				// establishes that proof; a heartbeat alone can never do so.
				c.appliedWireChecksum.Store(sourceChecksum)
				c.appliedPolicy.Store(&PolicyIdentity{Revision: snap.Revision, ChecksumSHA256: sourceChecksum, DocumentChecksumSHA256: snap.ChecksumSHA256})
				_ = c.persistLKGSource(&snap, sourceChecksum)
			} else if applied != sourceChecksum {
				return fmt.Errorf("snapshot revision %d was reused with a different checksum", current)
			}
			c.confirmAppliedPolicy(snap.Revision, sourceChecksum)
		}
		return nil
	}

	policy := PolicyIdentity{Revision: snap.Revision, ChecksumSHA256: sourceChecksum, DocumentChecksumSHA256: snap.ChecksumSHA256}
	if err := c.applyPolicy(policy, &snap.Document, onSnapshot); err != nil {
		return fmt.Errorf("apply snapshot: %w", err)
	}

	// Persist LKG after successful apply.
	if err := c.persistLKGSource(&snap, sourceChecksum); err != nil {
		slog.Warn("failed to persist LKG", "error", err, "path", c.lkgPath)
	}

	c.appliedWireChecksum.Store(sourceChecksum)
	c.appliedTypedChecksum.Store(snap.ChecksumSHA256)
	c.revision.Store(snap.Revision)
	c.confirmAppliedPolicy(snap.Revision, sourceChecksum)
	slog.Info("applied route snapshot via SSE", "revision", snap.Revision)
	return nil
}

// pollOnce performs a single polling request (fallback path).
func (c *Client) pollOnce(ctx context.Context, onSnapshot func(*contracts.RoutesDocument) error) error {
	since := c.revision.Load()
	if source, _ := c.appliedWireChecksum.Load().(string); source == "" {
		since = 0
	}
	url := fmt.Sprintf("%s/internal/snapshot?since=%d&instance=%s",
		c.baseURL, since, c.instanceID)

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("fetch snapshot: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		c.lastContact.Store(time.Now().UnixNano())
		revision, _ := strconv.ParseInt(resp.Header.Get("X-MCP-Snapshot-Revision"), 10, 64)
		c.confirmAppliedPolicy(revision, resp.Header.Get("X-MCP-Snapshot-Checksum-SHA256"))
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("snapshot endpoint returned %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}

	return c.handleSnapshotData(string(body), onSnapshot)
}

func (c *Client) loadLKG() (*contracts.GatewaySnapshot, error) {
	data, err := os.ReadFile(c.lkgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var source struct {
		Checksum string `json:"sourceChecksumSha256"`
	}
	_ = json.Unmarshal(data, &source)
	c.loadedSourceChecksum = source.Checksum
	var snap contracts.GatewaySnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		slog.Warn("ignoring invalid LKG file", "error", err)
		return nil, nil
	}

	// Legacy LKG files may lack version fields, but nothing else may be skipped:
	// the document shape and the checksum over its received bytes are still
	// enforced, and the snapshot is normalised onto the current envelope.
	if snap.APIVersion == "" || snap.Kind == "" {
		if err := contracts.ValidateLegacySnapshot(&snap); err != nil {
			slog.Warn("ignoring invalid legacy LKG snapshot", "error", err)
			return nil, nil
		}
		return &snap, nil
	}

	if err := contracts.ValidateReceivedSnapshot(&snap); err != nil {
		slog.Warn("ignoring invalid LKG snapshot", "error", err)
		return nil, nil
	}
	return &snap, nil
}

func (c *Client) persistLKG(snap *contracts.GatewaySnapshot) error {
	return c.persistLKGSource(snap, snap.ChecksumSHA256)
}

func (c *Client) persistLKGSource(snap *contracts.GatewaySnapshot, sourceChecksum string) error {
	dir := filepath.Dir(c.lkgPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(data, &envelope); err != nil {
		return err
	}
	envelope["sourceChecksumSha256"], _ = json.Marshal(sourceChecksum)
	data, err = json.MarshalIndent(envelope, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp := c.lkgPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.lkgPath)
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

func generateInstanceID() string {
	hostname, _ := os.Hostname()
	if hostname != "" {
		return hostname
	}
	return fmt.Sprintf("gateway-%d", os.Getpid())
}
