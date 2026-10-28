package store

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

func TestLearnedResourceRequestsRejectForeignRedirects(t *testing.T) {
	var calls atomic.Int32
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"serverIds":[]}`))
	}))
	defer foreign.Close()
	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, foreign.URL, 307) }))
	defer manager.Close()
	remote := NewRemoteLearnedResourceStore(manager.URL, "private-manager-token", time.Second)
	if err := remote.Remember(context.Background(), []contracts.LearnedResourceEntry{{Key: "key", ServerID: "server"}}); err == nil {
		t.Error("push accepted a foreign redirect")
	}
	if _, err := remote.Owners(context.Background(), "key"); err == nil {
		t.Error("lookup accepted a foreign redirect")
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("foreign service received %d internal requests", got)
	}
}

func TestLearnedResourceLookupEscapesTheKey(t *testing.T) {
	const key = "tenant&resource=ui://app?version=2+3"
	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != key || len(r.URL.Query()) != 1 {
			t.Errorf("lookup key changed: %v", r.URL.Query())
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"serverIds":[]}`))
	}))
	defer manager.Close()
	if _, err := NewRemoteLearnedResourceStore(manager.URL, "", time.Second).Owners(context.Background(), key); err != nil {
		t.Fatal(err)
	}
}
