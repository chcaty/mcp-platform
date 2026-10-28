package control

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/mcp-platform/contracts"
)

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
	url := c.snapshotURL("/stream", since)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("build SSE request: %w", err)
	}
	req.Header.Set("Accept", "text/event-stream")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.httpClient.Do(req)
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
						// Keep the applied cursor unchanged and enter the existing
						// polling fallback. Heartbeats alone cannot retry this version.
						return fmt.Errorf("process SSE snapshot: %w", err)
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
