package admission

import (
	"context"
	"testing"
)

func TestClosedControllerRejectsNewCallsInEveryMode(t *testing.T) {
	for _, mode := range []Mode{ModeOff, ModeObserve, ModeEnforce} {
		t.Run(string(mode), func(t *testing.T) {
			controller := New(Config{Mode: mode})
			controller.Close()
			for _, capacity := range []int{0, 1} {
				if verdict := controller.Admit(context.Background(), "server", KindSync, capacity, 0); verdict.Allowed {
					t.Fatalf("closed controller admitted a call with capacity %d", capacity)
				}
			}
		})
	}
}

func TestCanceledCallerDoesNotReserveCapacity(t *testing.T) {
	controller := New(Config{Mode: ModeEnforce})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	verdict := controller.Admit(ctx, "server", KindSync, 1, 0)
	if verdict.Release != nil {
		verdict.Release()
	}
	if verdict.Allowed || len(controller.Counters().Held) != 0 {
		t.Fatalf("canceled caller was admitted: %+v", verdict)
	}
}
