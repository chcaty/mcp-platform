package gatewayregistry

import (
	"context"
	"log/slog"
	"time"
)

// scheduleReconnect re-probes a route whose capability discovery failed. A
// later Reload, Remove or CloseAll cancels the pending probe, so an entry only
// ever has one outstanding timer.
func (r *Registry) scheduleReconnect(id string) {
	r.cancelReconnect(id)
	if len(r.options.ReconnectBackoff) == 0 {
		return
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	generation := r.generations[id]
	attempt := r.attempts[id]
	index := attempt
	if index >= len(r.options.ReconnectBackoff) {
		index = len(r.options.ReconnectBackoff) - 1
	}
	delay := r.options.ReconnectBackoff[index]
	r.mu.Unlock()

	timer := time.AfterFunc(delay, func() {
		unlock, err := r.lockRoute(context.Background(), id)
		if err != nil {
			return
		}
		defer unlock()
		r.mu.Lock()
		if r.closed || r.generations[id] != generation {
			r.mu.Unlock()
			return
		}
		delete(r.timers, id)
		entry, ok := r.entries[id]
		if !ok || !entry.snapshot.Config.Enabled {
			delete(r.attempts, id)
			r.mu.Unlock()
			return
		}
		r.attempts[id] = attempt + 1
		config := entry.snapshot.Config
		r.mu.Unlock()

		if _, err := r.reloadRoute(context.Background(), id, config); err != nil {
			slog.Debug("capability re-probe failed", "server", id, "error", err)
		}
	})
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		timer.Stop()
		return
	}
	r.timers[id] = timer
	r.mu.Unlock()
}

func (r *Registry) cancelReconnect(id string) {
	r.mu.Lock()
	r.nextGeneration++
	r.generations[id] = r.nextGeneration
	timer, ok := r.timers[id]
	if ok {
		delete(r.timers, id)
	}
	r.mu.Unlock()
	if ok && timer != nil {
		timer.Stop()
	}
}
