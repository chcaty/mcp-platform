package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestRuntimeRecoveryIsAsynchronousAndReportsFatalFailure(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	failure := errors.New("initial route persistence failed")
	recovery := startRuntimeRecovery(t.Context(), func(context.Context) error { close(entered); <-release; return failure })
	<-entered
	select {
	case <-recovery.done:
		t.Fatal("blocked recovery completed")
	default:
	}
	close(release)
	select {
	case err := <-recovery.failures:
		if !errors.Is(err, failure) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("runtime recovery failure was swallowed")
	}
}

func TestCleanupDeadlineNeverReleasesStateBeforeBackgroundWorkFinishes(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var recovered, httpStopped, localStopped, workersStopped, stateReleased atomic.Bool
	recovery := startRuntimeRecovery(t.Context(), func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		<-release
		recovered.Store(true)
		return ctx.Err()
	})
	<-entered
	cleanup := newControlCleanup(func(context.Context) error {
		if !recovered.Load() || !httpStopped.Load() || !localStopped.Load() {
			t.Error("workers closed before recovery/HTTP/local supervisor stopped")
		}
		workersStopped.Store(true)
		return nil
	}, func() error {
		if !workersStopped.Load() {
			t.Error("database/ownership released before workers exited")
		}
		stateReleased.Store(true)
		return nil
	})
	cleanup.recovery = recovery
	cleanup.closeHTTP = func(context.Context) error { httpStopped.Store(true); return nil }
	cleanup.closeLocal = func() { localStopped.Store(true) }
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := cleanup.Close(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Close=%v", err)
	}
	if stateReleased.Load() || workersStopped.Load() {
		t.Fatal("deadline caused early resource release")
	}
	close(release)
	ctx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	if err := cleanup.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if !stateReleased.Load() {
		t.Fatal("cleanup did not continue after timed-out wait")
	}
	if err := cleanup.Close(ctx); err != nil {
		t.Fatal(err)
	}
}
