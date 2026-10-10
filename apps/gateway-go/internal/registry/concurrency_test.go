package registry

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
)

func TestRegistryConcurrentAccess(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	r := New()

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			_ = r.Reload(context.Background(), "srv", RouteConfig{
				URL: fake.srv.URL, Transport: "http", Expose: true, Enabled: true,
			})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			_ = r.Get("srv")
			_ = r.List()
			_ = r.ClientFor("srv", "")
			_ = r.RoutablePods("srv")
			_ = r.SelectPod("srv")
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			_, _ = r.RawRequest(context.Background(), "srv", "", "tools/list", map[string]any{}, i)
		}
	}()
	wg.Wait()
}

func TestSDKParsesMultipleSSEEvents(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	fake.setRPCOverride(func(method string, id any, params map[string]any) (any, *jsonRPCError, string) {
		if method != "tools/call" {
			return nil, nil, ""
		}
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"value": "matching"}})
		return nil, nil, ": keepalive\n\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{}}\n\ndata: " + string(body) + "\n\n"
	})
	registry := New()
	defer registry.CloseAll()
	if err := registry.Reload(t.Context(), "app", RouteConfig{URL: fake.srv.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	result, err := registry.RawRequest(t.Context(), "app", "", "tools/call", nil, 3)
	if err != nil {
		t.Fatal(err)
	}
	if result.(map[string]any)["value"] != "matching" {
		t.Fatalf("result = %#v", result)
	}
}

func TestSelectPodTimeoutsAreBounded(t *testing.T) {
	t.Parallel()
	// The shared transport must apply sane timeouts (no unbounded dial).
	tr := New().transport.(*http.Transport)
	if tr.TLSHandshakeTimeout <= 0 || tr.IdleConnTimeout <= 0 {
		t.Fatalf("transport timeouts not configured: %+v", tr)
	}
	// ResponseHeaderTimeout is 0 on purpose: a separate header cap would override
	// MCP_REQUEST_TIMEOUT_MS for every `application/json` downstream. See
	// TestNoSeparateResponseHeaderCap — that is the assertion which fails against
	// the old 30s constant.
	if tr.ResponseHeaderTimeout != 0 {
		t.Fatalf("ResponseHeaderTimeout = %v, want 0 so MCP_REQUEST_TIMEOUT_MS governs", tr.ResponseHeaderTimeout)
	}
	if !tr.ForceAttemptHTTP2 {
		t.Fatal("HTTP/2 should be attempted for downstream multiplexing")
	}
}
