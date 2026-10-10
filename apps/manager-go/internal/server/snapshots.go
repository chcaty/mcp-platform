package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/platform"
)

const snapshotRevisionHeader = "X-MCP-Snapshot-Revision"
const snapshotChecksumHeader = "X-MCP-Snapshot-Checksum-SHA256"

// Snapshot confirmation is evidence of the Manager's actual current policy,
// not an echo of a Gateway's requested revision. Older clients ignore these
// additive fields; newer clients can bind freshness to the exact applied pair.
type snapshotConfirmation struct {
	Revision       int64  `json:"revision,omitempty"`
	ChecksumSHA256 string `json:"checksumSha256,omitempty"`
}

func confirmationForSnapshot(snapshot *contracts.GatewaySnapshot) snapshotConfirmation {
	if snapshot == nil {
		return snapshotConfirmation{}
	}
	return snapshotConfirmation{Revision: snapshot.Revision, ChecksumSHA256: snapshot.ChecksumSHA256}
}

func writeSnapshotPing(w io.Writer, snapshot *contracts.GatewaySnapshot) error {
	data, err := json.Marshal(confirmationForSnapshot(snapshot))
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: ping\ndata: %s\n\n", data)
	return err
}

// handleSnapshotPoll serves the Gateway's snapshot poll: 304 when the caller
// already holds the current revision, the snapshot otherwise.
func (s *Server) handleSnapshotPoll(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeControl(w, r) {
		return
	}
	if s.gateway == nil {
		platform.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Gateway control is not configured"})
		return
	}
	since := parseInt64(r.URL.Query().Get("since"))
	current := s.gateway.Current()
	if current != nil {
		w.Header().Set(snapshotRevisionHeader, strconv.FormatInt(current.Revision, 10))
		w.Header().Set(snapshotChecksumHeader, current.ChecksumSHA256)
	}
	if current == nil || current.Revision <= since {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	platform.WriteJSON(w, http.StatusOK, current)
}

// handleSnapshotStream streams new snapshots as Server-Sent Events, with a
// keep-alive ping so an idle connection is not reaped by an intermediary.
func (s *Server) handleSnapshotStream(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeControl(w, r) {
		return
	}
	if s.gateway == nil {
		platform.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Gateway control is not configured"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		platform.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": "Streaming not supported"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher.Flush()

	since := parseInt64(r.URL.Query().Get("since"))
	ctx := r.Context()
	for {
		// Snapshot and wake-up channel come from one locked read: taking them
		// separately let a publish land in between, replace the channel, and
		// leave that revision undelivered until the next publish or the
		// keep-alive ping below.
		current, changed := s.gateway.SnapshotAndWatch()
		if current != nil && current.Revision > since {
			data, err := json.Marshal(current)
			if err != nil {
				s.logger.Error("could not encode the gateway snapshot", "error", err)
				return
			}
			if _, err := fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", data); err != nil {
				return
			}
			flusher.Flush()
			since = current.Revision
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		case <-time.After(30 * time.Second):
			// Read again at send time: the revision captured before the wait can
			// be stale when the timer and a publication become ready together.
			if err := writeSnapshotPing(w, s.gateway.Current()); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// handleControlStatus reports the revision the Manager has published.
func (s *Server) handleControlStatus(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeControl(w, r) {
		return
	}
	revision := int64(0)
	if s.gateway != nil {
		if current := s.gateway.Current(); current != nil {
			revision = current.Revision
		}
	} else if s.plane != nil {
		revision = s.plane.Revision()
	}
	platform.WriteJSON(w, http.StatusOK, map[string]any{"revision": revision})
}

// parseInt64 parses a query parameter, treating garbage as zero.
func parseInt64(value string) int64 {
	if value == "" {
		return 0
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0
	}
	return parsed
}
