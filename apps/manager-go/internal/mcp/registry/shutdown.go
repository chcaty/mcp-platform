package registry

import (
	"context"
	"errors"
)

// beginOperation admits work before shutdown and joins the caller's cancellation
// with the registry lifetime. The mutex orders every Add before shutdown's Wait.
func (r *Registry) beginOperation(ctx context.Context) (context.Context, func(), error) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, nil, errors.New("Gateway registry is closed")
	}
	r.operations.Add(1)
	r.mu.Unlock()

	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(r.lifetime, cancel)
	if r.lifetime.Err() != nil {
		cancel()
	}
	return ctx, func() {
		stop()
		cancel()
		r.operations.Done()
	}, nil
}

// CloseAll stops new work, cancels probes and closes every client after admitted
// operations finish. A caller's deadline bounds its wait, not cleanup: a later
// call can wait for the same shutdown to complete.
func (r *Registry) CloseAll(ctx context.Context) error {
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		for id, timer := range r.timers {
			timer.Stop()
			delete(r.timers, id)
		}
		r.cancel()
		go r.finishShutdown()
	}
	r.mu.Unlock()

	select {
	case <-r.closeDone:
		return nil
	default:
	}
	select {
	case <-r.closeDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Registry) finishShutdown() {
	r.operations.Wait()
	r.mu.Lock()
	entries := make([]*registryEntry, 0, len(r.entries))
	for _, entry := range r.entries {
		entries = append(entries, entry)
	}
	clear(r.attempts)
	clear(r.generations)
	r.mu.Unlock()
	for _, entry := range entries {
		if entry.client != nil {
			_ = entry.client.Close()
		}
	}
	close(r.closeDone)
}
