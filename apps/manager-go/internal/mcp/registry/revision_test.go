package registry

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestWaitForRevisionRejectsRedirect(t *testing.T) {
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Add(1)
		_, _ = w.Write([]byte(`{"revision":10}`))
	}))
	defer target.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer origin.Close()
	for _, client := range []*http.Client{nil, origin.Client()} {
		registry := New(Options{GatewayBaseURL: origin.URL, ControlToken: "secret", HTTPClient: client})
		err := registry.WaitForRevision(t.Context(), 10, 20*time.Millisecond)
		if err == nil || redirected.Load() != 0 {
			t.Fatalf("redirect acknowledged revision or received credentials: error = %v, requests = %d", err, redirected.Load())
		}
	}
}

func TestServiceRevisionWaitsForEveryReadyReplica(t *testing.T) {
	var probesA, probesB atomic.Int32
	replica := func(probes *atomic.Int32, initiallyBehind bool) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/internal/control-status" || r.Host != "edge.platform.svc:8090" || r.Header.Get("Authorization") != "Bearer control" {
				t.Errorf("unexpected revision probe: path %q, host %q", r.URL.Path, r.Host)
			}
			revision := 10
			if probes.Add(1) == 1 && initiallyBehind {
				revision = 9
			}
			fmt.Fprintf(w, `{"revision":%d}`, revision)
		}))
	}
	a, b := replica(&probesA, false), replica(&probesB, true)
	defer a.Close()
	defer b.Close()
	var discoveryCalls atomic.Int32
	r := New(Options{GatewayBaseURL: "http://edge.platform.svc:8090", ControlToken: "control", RevisionTargets: func(context.Context) (map[string]string, error) {
		discoveryCalls.Add(1)
		return map[string]string{"pod-a": a.URL, "pod-b": b.URL}, nil
	}})
	if err := r.WaitForRevision(t.Context(), 10, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	if probesA.Load() < 1 || probesB.Load() < 2 || discoveryCalls.Load() < 3 {
		t.Fatalf("probes A/B = %d/%d, discoveries = %d", probesA.Load(), probesB.Load(), discoveryCalls.Load())
	}
}

func TestServiceRevisionChecksPodReplacementAtSameAddress(t *testing.T) {
	var probes, lists atomic.Int32
	pod := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { probes.Add(1); fmt.Fprint(w, `{"revision":11}`) }))
	defer pod.Close()
	r := New(Options{GatewayBaseURL: "http://gateway", RevisionTargets: func(context.Context) (map[string]string, error) {
		if lists.Add(1) == 1 {
			return map[string]string{"old-uid": pod.URL}, nil
		}
		return map[string]string{"new-uid": pod.URL}, nil
	}})
	if err := r.WaitForRevision(t.Context(), 10, 4*time.Second); err != nil {
		t.Fatal(err)
	}
	if probes.Load() != 2 || lists.Load() != 4 {
		t.Fatalf("probes = %d, discoveries = %d", probes.Load(), lists.Load())
	}
}

func TestServiceRevisionRefusesUnavailableMembership(t *testing.T) {
	var fallbackCalls atomic.Int32
	lb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fallbackCalls.Add(1); fmt.Fprint(w, `{"revision":99}`) }))
	defer lb.Close()
	r := New(Options{GatewayBaseURL: lb.URL, RevisionTargets: func(context.Context) (map[string]string, error) {
		return nil, errors.New("list EndpointSlices: forbidden")
	}})
	if err := r.WaitForRevision(t.Context(), 10, 30*time.Millisecond); err == nil || !strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("discovery error = %v", err)
	}
	r = New(Options{GatewayBaseURL: lb.URL, RevisionTargets: func(context.Context) (map[string]string, error) { return nil, nil }})
	if err := r.WaitForRevision(t.Context(), 10, 30*time.Millisecond); err == nil || !strings.Contains(err.Error(), "no ready replicas") {
		t.Fatalf("empty topology error = %v", err)
	}
	if fallbackCalls.Load() != 0 {
		t.Fatal("Service load balancer substituted for an unconfirmed topology")
	}
}

func TestServiceRevisionUsesServiceTLSIdentityWithoutProxy(t *testing.T) {
	// httptest's certificate contains example.com as a DNS SAN.
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS.ServerName != "example.com" || r.Host != "example.com" {
			t.Errorf("SNI = %q, Host = %q", r.TLS.ServerName, r.Host)
		}
		fmt.Fprint(w, `{"revision":1}`)
	}))
	defer server.Close()
	client := server.Client()
	transport := client.Transport.(*http.Transport).Clone()
	transport.Proxy = func(*http.Request) (*url.URL, error) { return nil, errors.New("Pod probe used HTTP proxy") }
	client.Transport = transport
	resolve := func(context.Context) (map[string]string, error) { return map[string]string{"pod-uid": server.URL}, nil }
	r := New(Options{GatewayBaseURL: "https://example.com", HTTPClient: client, RevisionTargets: resolve})
	if err := r.WaitForRevision(t.Context(), 1, time.Second); err != nil {
		t.Fatal(err)
	}
	r = New(Options{GatewayBaseURL: "https://different.example", HTTPClient: client, RevisionTargets: resolve})
	if err := r.WaitForRevision(t.Context(), 1, 100*time.Millisecond); err == nil {
		t.Fatal("accepted a certificate for the wrong Service")
	}
}

func TestServiceRevisionCancelsDiscoveryOnShutdown(t *testing.T) {
	started := make(chan struct{})
	r := New(Options{GatewayBaseURL: "http://gateway", RevisionTargets: func(ctx context.Context) (map[string]string, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	done := make(chan error, 1)
	go func() { done <- r.WaitForRevision(context.Background(), 1, time.Minute) }()
	<-started
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := r.CloseAll(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("wait error = %v", err)
	}
}
