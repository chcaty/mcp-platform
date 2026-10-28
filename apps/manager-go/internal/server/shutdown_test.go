package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestCloseTimeoutRetainsListenerUntilRequestsExit(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(httpServer.Close)
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	server := &Server{server: httpServer.Config}
	requestDone := make(chan struct{})
	go func() {
		defer close(requestDone)
		response, err := http.Get(httpServer.URL)
		if err == nil {
			_ = response.Body.Close()
		}
	}()
	<-entered
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := server.Close(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Close=%v", err)
	}
	if server.server == nil {
		t.Fatal("timed-out shutdown forgot requests that still hold application resources")
	}
	joined := make(chan error, 1)
	go func() { joined <- server.Close(t.Context()) }()
	releaseOnce.Do(func() { close(release) })
	select {
	case err := <-joined:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("second Close did not finish after requests exited")
	}
	<-requestDone
	if server.server != nil {
		t.Fatal("finished shutdown retained its listener")
	}
}
