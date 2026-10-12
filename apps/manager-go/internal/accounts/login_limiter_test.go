package accounts

import (
	"fmt"
	"testing"
	"time"
)

func TestLoginLimitsWindowScopeAndBudget(t *testing.T) {
	now := time.Now()
	l := LoginLimiter{now: func() time.Time { return now }}
	for range 10 {
		release, ok := l.Acquire("192.0.2.1:1", "Alice")
		if !ok {
			t.Fatal("early limit")
		}
		release()
		release()
	}
	if _, ok := l.Acquire("192.0.2.1:2", " alice "); ok {
		t.Fatal("account/source limit bypassed")
	}
	release, ok := l.Acquire("192.0.2.2:1", "alice")
	if !ok {
		t.Fatal("unrelated source blocked")
	}
	release()
	now = now.Add(time.Minute)
	release, ok = l.Acquire("192.0.2.1:2", "alice")
	if !ok {
		t.Fatal("window never recovers")
	}
	release()
	releases := []func(){}
	for i := range 4 {
		r, ok := l.Acquire("192.0.2.3:1", fmt.Sprint(i))
		if !ok {
			t.Fatal("unexpected budget")
		}
		releases = append(releases, r)
	}
	if _, ok := l.Acquire("192.0.2.4:1", "fifth"); ok {
		t.Fatal("password work concurrency unbounded")
	}
	for _, r := range releases {
		r()
	}
}

func TestLoginLimiterBoundsStoredKeys(t *testing.T) {
	l := LoginLimiter{windows: map[string]loginWindow{}}
	now := time.Now()
	for i := range 4096 {
		l.windows[fmt.Sprint(i)] = loginWindow{start: now}
	}
	if _, ok := l.Acquire("192.0.2.1:1234", "alice"); ok {
		t.Fatal("unbounded key storage")
	}
}
