package registry

import (
	"context"
	"errors"
	"sync"
)

var errRegistryClosed = errors.New("downstream registry is closed")

// initializeLifecycle requires lifecycleMu and also covers generation views
// created by Fork/Install, without sharing their cancellation ownership.
func (r *Registry) initializeLifecycle() {
	if r.lifetime != nil {
		return
	}
	r.lifetime, r.stopMutations = context.WithCancel(context.Background())
	r.cleanupContext, r.cancelCleanup = context.WithCancel(context.Background())
	r.closeDone = make(chan struct{})
}

func (r *Registry) beginMutation(ctx context.Context) (context.Context, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	r.lifecycleMu.Lock()
	r.initializeLifecycle()
	if r.closed {
		r.lifecycleMu.Unlock()
		return nil, nil, errRegistryClosed
	}
	// The same mutex orders admission before CloseAll's Wait and prevents Add
	// after shutdown has started.
	r.mutations.Add(1)
	lifetime := r.lifetime
	r.lifecycleMu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(lifetime, cancel)
	if lifetime.Err() != nil {
		cancel()
	}
	return ctx, func() { stop(); cancel(); r.mutations.Done() }, nil
}

func (r *Registry) isClosed() bool {
	r.lifecycleMu.Lock()
	defer r.lifecycleMu.Unlock()
	return r.closed
}

// CloseAllContext stops admission and cancels topology probes before waiting.
// The deadline bounds waiting and cancels remote cleanup; local ownership is
// still released in the background. Later calls can join the same shutdown.
func (r *Registry) CloseAllContext(ctx context.Context) error {
	r.lifecycleMu.Lock()
	r.initializeLifecycle()
	if !r.closed {
		r.closed = true
		r.stopMutations()
		go r.finishClose()
	}
	done := r.closeDone
	r.lifecycleMu.Unlock()
	stop := context.AfterFunc(ctx, r.cancelCleanup)
	defer stop()
	if err := ctx.Err(); err != nil {
		r.cancelCleanup()
		return err
	}
	select {
	case <-done:
		return nil
	default:
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		r.cancelCleanup()
		return ctx.Err()
	}
}

func (r *Registry) finishClose() {
	r.mutations.Wait()
	r.topologyMu.Lock()
	r.mu.Lock()
	old := r.servers
	r.servers = make(map[string]*serverEntry)
	r.mu.Unlock()
	r.topologyMu.Unlock()
	var group sync.WaitGroup
	for _, entry := range old {
		group.Add(1)
		go func() { defer group.Done(); r.retireConnections(r.cleanupContext, entry, nil) }()
	}
	group.Wait()
	r.cancelCleanup()
	close(r.closeDone)
}
