package registry

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestCloseAllCancelsPendingReloadWithinDeadline(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		_, _ = io.Copy(io.Discard, request.Body)
		enteredOnce.Do(func() { close(entered) })
		<-release
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	r := New(WithConnectTimeout(time.Second))
	reloaded := make(chan error, 1)
	go func() {
		reloaded <- r.Reload(context.Background(), "slow", RouteConfig{Enabled: true, URL: server.URL})
	}()
	<-entered
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	closed := make(chan error, 1)
	go func() { closed <- r.CloseAllContext(ctx) }()
	select {
	case err := <-closed:
		if err != nil && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	case <-time.After(200 * time.Millisecond):
		releaseOnce.Do(func() { close(release) })
		<-closed
		t.Fatal("close ignored its deadline while waiting for a remote reload")
	}
	select {
	case err := <-reloaded:
		if err == nil {
			t.Fatal("shutdown reload unexpectedly succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown did not cancel the in-flight reload")
	}
	if err := r.CloseAllContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(r.List()) != 0 {
		t.Fatal("reload published a route after shutdown")
	}
}

func TestClosedRegistryRejectsLateTopologyAndNewForks(t *testing.T) {
	r := New()
	if err := r.CloseAllContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	config := RouteConfig{Enabled: false}
	if err := r.Reload(t.Context(), "late", config); err == nil {
		t.Fatal("closed registry accepted a late reload")
	}
	fork := r.Fork()
	defer fork.CloseAll()
	if err := fork.Reload(t.Context(), "forked", config); err == nil {
		t.Fatal("fork reopened a closed registry")
	}
	candidate := New()
	defer candidate.CloseAll()
	if err := candidate.Reload(t.Context(), "candidate", config); err != nil {
		t.Fatal(err)
	}
	displaced := r.Install(candidate)
	defer displaced.CloseAll()
	if r.Get("candidate") != nil || candidate.Get("candidate") == nil {
		t.Fatal("install reopened the closed target or damaged its candidate")
	}
}

func TestConcurrentShutdownOrdersMutationAdmission(t *testing.T) {
	for range 10 {
		r := New()
		start := make(chan struct{})
		var workers sync.WaitGroup
		for index := range 24 {
			workers.Go(func() {
				<-start
				if index%3 == 0 {
					_ = r.CloseAllContext(t.Context())
				} else {
					_ = r.Reload(t.Context(), "route", RouteConfig{Enabled: false})
				}
			})
		}
		close(start)
		workers.Wait()
		if err := r.CloseAllContext(t.Context()); err != nil {
			t.Fatal(err)
		}
		if len(r.List()) != 0 {
			t.Fatal("a concurrently admitted mutation survived shutdown")
		}
	}
}
