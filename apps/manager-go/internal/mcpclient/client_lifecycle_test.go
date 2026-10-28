package mcpclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPendingRequestStops(t *testing.T) {
	for _, mode := range []string{"cancel", "timeout", "close"} {
		t.Run(mode, func(t *testing.T) {
			started := make(chan struct{})
			stopped := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				req := decodeRPCRequest(t, r)
				switch req.Method {
				case "server/discover":
					writeJSONRPCError(w, req.ID, -32601, "legacy peer")
				case "initialize":
					writeJSONRPC(w, req.ID, initializeResultJSON(map[string]any{}))
				case "notifications/initialized":
					w.WriteHeader(http.StatusAccepted)
				default:
					close(started)
					<-r.Context().Done()
					close(stopped)
				}
			}))
			defer server.Close()
			timeout := 5 * time.Second
			if mode == "timeout" {
				timeout = time.Second
			}
			client, err := Connect(t.Context(), server.URL, Options{Timeout: timeout})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			result := make(chan error, 1)
			go func() { result <- client.Ping(ctx) }()
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("request never started")
			}
			switch mode {
			case "cancel":
				cancel()
			case "close":
				if err := client.Close(); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case err := <-result:
				if mode == "timeout" {
					if !errors.Is(err, context.DeadlineExceeded) {
						t.Errorf("timeout error = %v", err)
					}
				} else if !errors.Is(err, context.Canceled) && !strings.Contains(err.Error(), "closed") {
					t.Errorf("cancellation error = %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("request did not stop")
			}
			select {
			case <-stopped:
			case <-time.After(5 * time.Second):
				t.Fatal("HTTP request context was not cancelled")
			}
		})
	}
}

func TestSDKConnectLifetimeIsNotHandshakeContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRPCRequest(t, r)
		switch req.Method {
		case "server/discover":
			writeJSONRPCError(w, req.ID, -32601, "legacy peer")
		case "initialize":
			writeJSONRPC(w, req.ID, initializeResultJSON(map[string]any{}))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		default:
			writeJSONRPC(w, req.ID, map[string]any{})
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(t.Context())
	client, err := Connect(ctx, server.URL, Options{})
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.Ping(t.Context()); err != nil {
		t.Fatal(err)
	}
}
