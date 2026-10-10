package registry

import (
	"context"
	"sync"
)

type routeMutation struct {
	token chan struct{}
	refs  int
}

// lockRoute serializes mutations of one route while allowing unrelated slow
// handshakes to progress independently. Idle locks are removed, so churn in
// server IDs cannot grow this table forever.
func (r *Registry) lockRoute(ctx context.Context, id string) (func(), error) {
	r.routeMu.Lock()
	if r.routeLocks == nil {
		r.routeLocks = make(map[string]*routeMutation)
	}
	lock := r.routeLocks[id]
	if lock == nil {
		lock = &routeMutation{token: make(chan struct{}, 1)}
		r.routeLocks[id] = lock
	}
	lock.refs++
	r.routeMu.Unlock()
	releaseRef := func() {
		r.routeMu.Lock()
		lock.refs--
		if lock.refs == 0 {
			delete(r.routeLocks, id)
		}
		r.routeMu.Unlock()
	}
	select {
	case lock.token <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-lock.token; releaseRef() }) }, nil
	case <-ctx.Done():
		releaseRef()
		return nil, ctx.Err()
	}
}
