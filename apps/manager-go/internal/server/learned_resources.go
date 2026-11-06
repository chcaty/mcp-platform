package server

import (
	"encoding/json"
	"net/http"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/httpx"
)

// handleLearnedResources mirrors the shared dynamic-resource routing table
// endpoint: Gateway replicas push ownership records here and look them up again.
func (s *Server) handleLearnedResources(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeControl(w, r) {
		return
	}
	if s.learned == nil {
		httpx.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Learned-resource store is not configured"})
		return
	}

	switch r.Method {
	case http.MethodPost:
		entries, ok := decodeLearnedResourcePush(w, r)
		if !ok {
			httpx.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid learned-resource payload"})
			return
		}
		if err := s.learned.Remember(r.Context(), entries); err != nil {
			s.logger.Error("learned-resource push failed", "error", err)
			httpx.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": "learned-resource push failed"})
			return
		}
		httpx.WriteJSON(w, http.StatusAccepted, map[string]any{"accepted": len(entries)})

	case http.MethodGet:
		key := r.URL.Query().Get("key")
		if !contracts.IsLearnedResourceKey(key) {
			httpx.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "key must be a sha256 hex digest"})
			return
		}
		owners, err := s.learned.Targets(r.Context(), key)
		if err != nil {
			s.logger.Error("learned-resource lookup failed", "error", err)
			httpx.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": "learned-resource lookup failed"})
			return
		}
		owners = contracts.MergeLearnedResourceOwners(owners)
		httpx.WriteJSON(w, http.StatusOK, contracts.LearnedResourceLookup{ServerIDs: contracts.LearnedResourceServerIDs(owners), Owners: owners})

	default:
		w.Header().Set("Allow", "GET, POST")
		httpx.WriteJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "Method not allowed"})
	}
}

// --- Helpers -------------------------------------------------------------

// decodeLearnedResourcePush decodes and validates a learned-resource push.
// Mirrors isLearnedResourcePush: the payload must carry an `entries` array whose
// members name both a key and a server id.
func decodeLearnedResourcePush(w http.ResponseWriter, r *http.Request) ([]contracts.LearnedResourceEntry, bool) {
	var payload map[string]any
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpx.JSONBodyLimit())).Decode(&payload); err != nil {
		return nil, false
	}
	if !contracts.IsLearnedResourcePush(payload) {
		return nil, false
	}
	data, err := json.Marshal(payload["entries"])
	if err != nil {
		return nil, false
	}
	var entries []contracts.LearnedResourceEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, false
	}
	if len(entries) > contracts.LearnedResourceMaxPush {
		return nil, false
	}
	return entries, true
}
