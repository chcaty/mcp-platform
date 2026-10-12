package control

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/mcp-platform/contracts"
)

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
	url := c.snapshotURL("", since)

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
