package registry

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestConnectDoesNotStartRetryAfterWindow(t *testing.T) {
	t.Setenv("GATEWAY_CONNECT_TIMEOUT_MS", "25") // Less than the retry interval.
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct{ Method string }
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		if request.Method == "server/discover" {
			attempts.Add(1)
		}
		http.Error(w, "route unavailable", http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	registry := New(Options{})
	t.Cleanup(func() { _ = registry.CloseAll(context.Background()) })
	_, err := registry.connect(t.Context(), server.URL, "")
	if got := attempts.Load(); got != 1 {
		t.Errorf("connection attempts = %d, want 1", got)
	}
	if err == nil || !strings.Contains(err.Error(), "route unavailable") {
		t.Fatalf("lost the last Gateway error: %v", err)
	}
}

func TestConnectHonorsCallerCancellation(t *testing.T) {
	t.Setenv("GATEWAY_CONNECT_TIMEOUT_MS", "5000")
	failed := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct{ Method string }
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		http.Error(w, "route unavailable", http.StatusServiceUnavailable)
		if request.Method == "initialize" {
			select {
			case failed <- struct{}{}:
			default:
			}
		}
	}))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	registry := New(Options{})
	t.Cleanup(func() { _ = registry.CloseAll(context.Background()) })
	result := make(chan error, 1)
	go func() { _, err := registry.connect(ctx, server.URL, ""); result <- err }()
	waitShutdownSignal(t, failed, "Gateway handshake failure")
	cancel()
	if err := waitShutdownError(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error = %v", err)
	}
}
