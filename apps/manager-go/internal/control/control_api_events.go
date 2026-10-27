package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/mcp-platform/manager/internal/accounts"
)

func (api *ControlAPI) apiRepositoryEvents(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) || api.apiGate(w, capabilityRepositories) {
		return
	}
	if _, ok := w.(http.Flusher); !ok {
		apiError(w, http.StatusInternalServerError, "Streaming not supported")
		return
	}
	repoID := r.URL.Query().Get("repoId")
	current, err := api.repositoryEventState(r, repoID, nil)
	if err != nil {
		if errors.Is(err, errEventRepository) {
			apiError(w, http.StatusNotFound, err.Error())
		} else {
			api.logger.Error("repository event state unavailable", "error", err)
			apiError(w, http.StatusServiceUnavailable, errEventsUnavailable.Error())
		}
		return
	}
	valid, err := api.eventSessionValid(r)
	if err != nil {
		apiError(w, http.StatusServiceUnavailable, "Account service is unavailable")
		return
	}
	if !valid {
		apiError(w, http.StatusUnauthorized, "Authentication required")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "private, no-cache, no-transform")
	w.Header().Set("Vary", "Cookie")
	w.Header().Set("X-Accel-Buffering", "no")
	// Reconnect always resynchronizes, including with Last-Event-ID. This stream
	// invalidates authorized reads; it is not a durable replay log.
	if err := writeRepositoryEvent(w, "ready", apiRepositoryEvent{Revision: current.revision, RepoID: repoID, Resources: current.resources(nil, repoID)}); err != nil {
		return
	}
	interval := api.eventHeartbeat
	if interval <= 0 {
		interval = 20 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		heartbeat := false
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			heartbeat = true
		case <-current.catalog.Changed:
		case <-current.builds.Changed:
		case <-current.deployments.Changed:
		case <-current.pipelines.Changed:
		}
		if !heartbeat {
			// Coalesce adjacent transitions without retaining a buffered log.
			timer := time.NewTimer(40 * time.Millisecond)
			select {
			case <-r.Context().Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		next, err := api.repositoryEventState(r, repoID, &current)
		if err != nil {
			kind := "unavailable"
			if errors.Is(err, errEventRepository) {
				kind = "access-changed"
			}
			_ = writeRepositoryEvent(w, kind, struct{}{})
			return
		}
		resources := next.resources(&current, repoID)
		if heartbeat || len(resources) > 0 {
			valid, err := api.eventSessionValid(r)
			if err != nil {
				_ = writeRepositoryEvent(w, "unavailable", struct{}{})
				return
			}
			if !valid {
				_ = writeRepositoryEvent(w, "access-changed", struct{}{})
				return
			}
		}
		if len(resources) > 0 {
			if err := writeRepositoryEvent(w, "changed", apiRepositoryEvent{Revision: next.revision, RepoID: repoID, Resources: resources}); err != nil {
				return
			}
		} else if heartbeat {
			if err := writeEventBytes(w, ": keep-alive\n\n"); err != nil {
				return
			}
		}
		current = next
	}
}

func (api *ControlAPI) eventSessionValid(r *http.Request) (bool, error) {
	if api.accounts == nil {
		return true, nil
	}
	cookie, err := r.Cookie(apiSessionCookie)
	if err != nil {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	current, err := api.accounts.Authenticate(ctx, cookie.Value)
	if err != nil {
		return false, err
	}
	return sameEventPermissions(api.currentAccount(r), current), nil
}

func sameEventPermissions(previous, current *accounts.Account) bool {
	if previous == nil || current == nil || previous.ID != current.ID || previous.Role != current.Role || !current.Enabled {
		return false
	}
	oldIDs, newIDs := slices.Clone(previous.MCPIDs), slices.Clone(current.MCPIDs)
	slices.Sort(oldIDs)
	slices.Sort(newIDs)
	return slices.Equal(oldIDs, newIDs)
}

func writeRepositoryEvent(w http.ResponseWriter, kind string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	id := ""
	if event, ok := payload.(apiRepositoryEvent); ok {
		id = "id: " + event.Revision + "\n"
	}
	return writeEventBytes(w, fmt.Sprintf("retry: 3000\n%sevent: %s\ndata: %s\n\n", id, kind, data))
}

func writeEventBytes(w http.ResponseWriter, data string) error {
	controller := http.NewResponseController(w)
	if err := controller.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	if _, err := fmt.Fprint(w, data); err != nil {
		return err
	}
	if err := controller.Flush(); err != nil {
		return err
	}
	// Bound each write, then allow an idle stream to wait for its heartbeat.
	// An expired response deadline cannot be extended by a later message.
	if err := controller.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	return nil
}
