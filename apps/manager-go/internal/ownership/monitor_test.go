package ownership

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestFailedCheckPermanentlyCancelsOwnership(t *testing.T) {
	failure := errors.New("ownership session disconnected")
	var checks atomic.Int32
	session := &testSession{check: func(context.Context) error { checks.Add(1); return failure }}
	guard := monitoredGuard(session, time.Millisecond, time.Second)
	t.Cleanup(func() { _ = guard.Close() })
	select {
	case <-guard.Context().Done():
	case <-time.After(time.Second):
		t.Fatal("ownership loss did not cancel the lifetime")
	}
	if cause := context.Cause(guard.Context()); !errors.Is(cause, ErrLost) || !errors.Is(cause, failure) {
		t.Fatalf("loss cause = %v", cause)
	}
	<-guard.monitorDone
	if got := checks.Load(); got != 1 {
		t.Fatalf("lost ownership must not be silently reacquired, checks = %d", got)
	}
	if err := guard.Close(); err != nil {
		t.Fatal(err)
	}
	if !session.closed.Load() {
		t.Fatal("ownership connection was not closed")
	}
}

func TestCloseCancelsCheckBeforeClosingTheConnection(t *testing.T) {
	entered, exited := make(chan struct{}), make(chan struct{})
	session := &testSession{
		check: func(ctx context.Context) error {
			close(entered)
			<-ctx.Done()
			close(exited)
			return ctx.Err()
		},
		onClose: func() {
			select {
			case <-exited:
			default:
				t.Error("connection closed while still in use by the monitor")
			}
		},
	}
	guard := monitoredGuard(session, time.Millisecond, time.Minute)
	t.Cleanup(func() { _ = guard.Close() })
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("monitor did not start")
	}
	if err := guard.Close(); err != nil {
		t.Fatal(err)
	}
	if cause := context.Cause(guard.Context()); !errors.Is(cause, context.Canceled) || errors.Is(cause, ErrLost) {
		t.Fatalf("normal close was reported as ownership loss: %v", cause)
	}
}

func TestCheckDeadlineStopsManagerEvenWhenTheServerDoesNotAnswer(t *testing.T) {
	session := &testSession{check: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }}
	guard := monitoredGuard(session, time.Millisecond, 10*time.Millisecond)
	t.Cleanup(func() { _ = guard.Close() })
	select {
	case <-guard.Context().Done():
	case <-time.After(time.Second):
		t.Fatal("hung ownership check did not expire")
	}
	if cause := context.Cause(guard.Context()); !errors.Is(cause, context.DeadlineExceeded) || !errors.Is(cause, ErrLost) {
		t.Fatalf("deadline cause = %v", cause)
	}
}

type testSession struct {
	check   func(context.Context) error
	onClose func()
	closed  atomic.Bool
}

func (s *testSession) Check(ctx context.Context) error { return s.check(ctx) }
func (s *testSession) Close(context.Context) error {
	if s.onClose != nil {
		s.onClose()
	}
	s.closed.Store(true)
	return nil
}

func monitoredGuard(session ownershipSession, interval, timeout time.Duration) *Guard {
	ctx, cancel := context.WithCancelCause(context.Background())
	guard := &Guard{ctx: ctx, cancel: cancel, session: session}
	guard.startMonitor(interval, timeout)
	return guard
}
