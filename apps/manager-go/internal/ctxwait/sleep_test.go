package ctxwait

import (
	"context"
	"testing"
	"time"
)

func TestSleep(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, test := range []struct {
		name  string
		ctx   context.Context
		delay time.Duration
		want  bool
	}{
		{"elapsed timer", context.Background(), time.Millisecond, true},
		{"zero delay", context.Background(), 0, true},
		{"negative delay", context.Background(), -time.Second, true},
		{"canceled timer", canceled, time.Hour, false},
		{"canceled zero delay", canceled, 0, false},
		{"canceled negative delay", canceled, -time.Second, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := Sleep(test.ctx, test.delay); got != test.want {
				t.Fatalf("Sleep() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestSleepInterrupted(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan bool, 1)
	go func() { done <- Sleep(ctx, time.Hour) }()
	cancel()
	select {
	case elapsed := <-done:
		if elapsed {
			t.Fatal("canceled wait reported an elapsed timer")
		}
	case <-time.After(time.Second):
		t.Fatal("wait did not stop after cancellation")
	}
}
