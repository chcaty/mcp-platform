package server

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/platform"
)

// learnedResourceKeyPattern is the shape of a learned-resource lookup key: a
// sha256 hex digest. Mirrors the check in the removed apps/manager/src/server.ts.
var learnedResourceKeyPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// handleLearnedResources mirrors the shared dynamic-resource routing table
// endpoint: Gateway replicas push ownership records here and look them up again.
func (s *Server) handleLearnedResources(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeControl(w, r) {
		return
	}
	if s.learned == nil {
		platform.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Learned-resource store is not configured"})
		return
	}

	switch r.Method {
	case http.MethodPost:
		entries, ok := decodeLearnedResourcePush(w, r)
		if !ok {
			platform.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid learned-resource payload"})
			return
		}
		if err := s.learned.Remember(r.Context(), entries); err != nil {
			s.logger.Error("learned-resource push failed", "error", err)
			platform.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": "learned-resource push failed"})
			return
		}
		platform.WriteJSON(w, http.StatusAccepted, map[string]any{"accepted": len(entries)})

	case http.MethodGet:
		key := r.URL.Query().Get("key")
		if !learnedResourceKeyPattern.MatchString(key) {
			platform.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "key must be a sha256 hex digest"})
			return
		}
		ids, err := s.learned.Owners(r.Context(), key)
		if err != nil {
			s.logger.Error("learned-resource lookup failed", "error", err)
			platform.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": "learned-resource lookup failed"})
			return
		}
		if ids == nil {
			ids = []string{}
		}
		platform.WriteJSON(w, http.StatusOK, contracts.LearnedResourceLookup{ServerIDs: ids})

	default:
		w.Header().Set("Allow", "GET, POST")
		platform.WriteJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "Method not allowed"})
	}
}

// --- Helpers -------------------------------------------------------------

// decodeLearnedResourcePush decodes and validates a learned-resource push.
// Mirrors isLearnedResourcePush: the payload must carry an `entries` array whose
// members name both a key and a server id.
func decodeLearnedResourcePush(w http.ResponseWriter, r *http.Request) ([]contracts.LearnedResourceEntry, bool) {
	var payload struct {
		Entries json.RawMessage `json:"entries"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, platform.JSONBodyLimit())).Decode(&payload); err != nil {
		return nil, false
	}
	if len(payload.Entries) == 0 {
		return nil, false
	}
	var entries []contracts.LearnedResourceEntry
	if err := json.Unmarshal(payload.Entries, &entries); err != nil {
		return nil, false
	}
	for _, entry := range entries {
		if strings.TrimSpace(entry.Key) == "" || strings.TrimSpace(entry.ServerID) == "" {
			return nil, false
		}
	}
	return entries, true
}
