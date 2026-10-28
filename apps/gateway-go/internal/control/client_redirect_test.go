package control

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestManagerRequestsRejectRedirectsToAnotherOrigin(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "poll", true: "stream"}[stream], func(t *testing.T) {
			var foreignCalls atomic.Int32
			foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { foreignCalls.Add(1); w.WriteHeader(204) }))
			defer foreign.Close()
			manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, foreign.URL, 307) }))
			defer manager.Close()
			client := NewClient(manager.URL, "", "test", "private-manager-token", time.Second)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			apply := func(*contracts.RoutesDocument) error { return nil }
			var err error
			if stream {
				err = client.streamSSE(ctx, apply)
			} else {
				err = client.pollOnce(ctx, apply)
			}
			if err == nil || foreignCalls.Load() != 0 {
				t.Fatalf("Manager request followed a foreign redirect: calls=%d, err=%v", foreignCalls.Load(), err)
			}
		})
	}
}
