package app

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type topologyObserverStub struct {
	changes chan struct{}
	started chan struct{}
	stopped chan struct{}
	start   func() error
}

func (o *topologyObserverStub) StartPodCache(context.Context) (<-chan struct{}, func(), error) {
	if o.start != nil {
		if err := o.start(); err != nil {
			return nil, nil, err
		}
	}
	close(o.started)
	return o.changes, sync.OnceFunc(func() { close(o.stopped) }), nil
}

func TestTopologyRefreshRespondsToPodChangesAndJoinsOnStop(t *testing.T) {
	observer := &topologyObserverStub{changes: make(chan struct{}, 1), started: make(chan struct{}), stopped: make(chan struct{})}
	entered, finished := make(chan struct{}), make(chan struct{})
	stop := startTopologyLoop(context.Background(), time.Hour, func(ctx context.Context) (bool, error) {
		close(entered)
		<-ctx.Done()
		close(finished)
		return false, ctx.Err()
	}, observer, discardLogger())
	t.Cleanup(stop)
	<-observer.started
	observer.changes <- struct{}{}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("Pod event waited for the periodic topology tick")
	}
	stop()
	select {
	case <-finished:
	default:
		t.Fatal("stop returned before active topology work ended")
	}
	select {
	case <-observer.stopped:
	default:
		t.Fatal("stop returned before Pod informer shutdown")
	}
	stop()
}

func TestTopologyRefreshRetriesUnavailableCacheStartup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var attempts atomic.Int32
		observer := &topologyObserverStub{changes: make(chan struct{}, 1), started: make(chan struct{}), stopped: make(chan struct{}), start: func() error {
			if attempts.Add(1) == 1 {
				return errors.New("kubeconfig temporarily unavailable")
			}
			return nil
		}}
		refreshed := make(chan struct{}, 2)
		stop := startTopologyLoop(t.Context(), time.Second, func(context.Context) (bool, error) { refreshed <- struct{}{}; return false, nil }, observer, discardLogger())
		synctest.Wait()
		if attempts.Load() != 1 {
			t.Fatalf("cache startup attempts=%d, want 1", attempts.Load())
		}
		<-observer.started
		<-refreshed
		if attempts.Load() != 2 {
			t.Fatalf("cache startup was not retried: %d", attempts.Load())
		}
		observer.changes <- struct{}{}
		<-refreshed
		stop()
	})
}
