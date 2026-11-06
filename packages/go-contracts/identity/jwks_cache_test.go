package identity

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestJWKSResponseSizeLimit(t *testing.T) {
	const document = `{"keys":[{"kid":"key"}]}`
	for _, size := range []int{maxIdentityResponseBytes, maxIdentityResponseBytes + 1} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(document + strings.Repeat(" ", size-len(document))))
		}))
		t.Cleanup(server.Close)
		client := NewJWKSClient(JWKSOptions{URI: server.URL})
		_, err := client.Keys(t.Context())
		if size == maxIdentityResponseBytes && err != nil {
			t.Fatal(err)
		}
		if size > maxIdentityResponseBytes && !errors.Is(err, ErrJWKSUnavailable) {
			t.Fatalf("Keys accepted oversized JWKS: %v", err)
		}
	}
}

func TestJWKSReturnedMetadataDoesNotAliasCache(t *testing.T) {
	server := newJWKSServer(t, JWK{Kid: "key", KeyOps: json.RawMessage(`["verify"]`), Ext: json.RawMessage(`true`)})
	client := NewJWKSClient(JWKSOptions{URI: server.URL})
	keys, err := client.Keys(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	keys[0].KeyOps[2] = 'x'
	keys[0].Ext[0] = 'f'
	again, err := client.Keys(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if string(again[0].KeyOps) != `["verify"]` || string(again[0].Ext) != `true` {
		t.Fatalf("caller changed cached key eligibility: key_ops=%s ext=%s", again[0].KeyOps, again[0].Ext)
	}
	if server.fetchCount() != 1 {
		t.Fatal("metadata isolation unexpectedly forced another fetch")
	}
}

func TestJWKSRefreshWaitObeysCallerCancellation(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		_, _ = w.Write([]byte(`{"keys":[{"kid":"key"}]}`))
	}))
	t.Cleanup(server.Close)
	client := NewJWKSClient(JWKSOptions{URI: server.URL})
	first := make(chan error, 1)
	go func() { _, err := client.Keys(context.Background()); first <- err }()
	t.Cleanup(func() { close(release); <-first })
	<-entered
	ctx, cancel := context.WithCancel(t.Context())
	waiting := make(chan error, 1)
	go func() { _, err := client.Keys(ctx); waiting <- err }()
	cancel()
	select {
	case err := <-waiting:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("waiting Keys returned %v, want cancellation", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled caller still waits for another request's JWKS download")
	}
}
