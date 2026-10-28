package registry

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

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

func TestRequestTimeoutDefaultsToSixtySeconds(t *testing.T) {
	t.Parallel()
	if got := New().requestTimeoutOrDefault(); got != 60*time.Second {
		t.Fatalf("request timeout = %v, want the 60s default", got)
	}
}

func TestWithRequestTimeoutIgnoresNonPositive(t *testing.T) {
	t.Parallel()
	// "0" must not read as "wait forever": a non-positive option keeps the
	// default bound, exactly like an unset or non-numeric MCP_REQUEST_TIMEOUT_MS.
	for _, value := range []time.Duration{0, -time.Second} {
		if got := New(WithRequestTimeout(value)).requestTimeoutOrDefault(); got != defaultRequestTimeout {
			t.Errorf("WithRequestTimeout(%v) resolved to %v, want %v", value, got, defaultRequestTimeout)
		}
	}
}

func TestConfiguredRequestTimeoutBoundsDownstreamCall(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	// The slow path never answers on its own; it returns as soon as the caller
	// gives up, so the test cannot outlive the bound it is asserting.
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		var rpc struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal(body, &rpc)
		if rpc.Method == "tools/call" {
			<-req.Context().Done()
			return
		}
		// The handshake must stay fast: only the forwarded call is starved.
		req.Body = io.NopCloser(bytes.NewReader(body))
		fake.handle(w, req)
	}))
	t.Cleanup(slow.Close)

	r := New(WithRequestTimeout(50 * time.Millisecond))
	if err := r.Reload(t.Context(), "srv", RouteConfig{Enabled: true, URL: slow.URL}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	start := time.Now()
	if _, err := r.RawRequest(t.Context(), "srv", "", "tools/call", map[string]any{"name": "echo"}, 7); err == nil {
		t.Fatal("a downstream that never answers must fail the call")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("call took %v, want it bounded near the configured 50ms: a hard-coded 60s default would win here", elapsed)
	}
}

// TestNoSeparateResponseHeaderCap is the regression test for the hard-coded
// header cap: the shared downstream transport used to carry
// `ResponseHeaderTimeout: 30 * time.Second`.
//
// That field is a bound of its own, independent of the request-level ones, so it
// clamped MCP_REQUEST_TIMEOUT_MS from above. A downstream answering
// `application/json` writes its headers only when the work finishes, so an
// operator raising the knob to 300000 for a 90-second tool still failed at 30s
// with `net/http: timeout awaiting response headers`, while an SSE/early-header
// downstream looked fine. Asserting 0 here fails against the old constant for
// every configured bound, which is what makes it the discriminating test: the
// wall-clock variant (30s+) is impractical in a unit test.
func TestNoSeparateResponseHeaderCap(t *testing.T) {
	t.Parallel()
	for _, configured := range []time.Duration{50 * time.Millisecond, defaultRequestTimeout, 300 * time.Second} {
		r := New(WithRequestTimeout(configured))
		tr, ok := r.transport.(*http.Transport)
		if !ok {
			t.Fatalf("transport type = %T, want *http.Transport", r.transport)
		}
		if tr.ResponseHeaderTimeout != 0 {
			t.Errorf("MCP_REQUEST_TIMEOUT_MS=%v: ResponseHeaderTimeout = %v, want 0; a value here caps every request regardless of the knob (30s did exactly that)",
				configured, tr.ResponseHeaderTimeout)
		}
	}
}

// TestLateHeaderDownstreamIsBoundedByRequestTimeout is the integration-style
// half of the same guarantee: a downstream that withholds its response headers
// well past the configured bound must be cut off by the request timeout
// (MCP_REQUEST_TIMEOUT_MS → http.Client.Timeout and the exchange context
// deadline), not by anything on the transport.
//
// It cannot distinguish the old constant on its own — 100ms is below both the
// old 30s cap and the new no-cap — which is why TestNoSeparateResponseHeaderCap
// asserts the transport field directly. What it pins is the coupling that
// replaced the cap: the header wait is still bounded, just by the knob.
func TestLateHeaderDownstreamIsBoundedByRequestTimeout(t *testing.T) {
	t.Parallel()
	const delayed = 5 * time.Second
	fake := newFakeMCP(t)
	// tools/call writes nothing at all until `delayed`: application/json headers
	// are only written once the handler returns, which is the shape the old
	// header cap cut short.
	late := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		var rpc struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal(body, &rpc)
		if rpc.Method == "tools/call" {
			select {
			case <-time.After(delayed):
			case <-req.Context().Done():
			}
			return
		}
		// The handshake must stay fast, or the connection itself would fail.
		req.Body = io.NopCloser(bytes.NewReader(body))
		fake.handle(w, req)
	}))
	t.Cleanup(late.Close)

	const bound = 100 * time.Millisecond
	r := New(WithRequestTimeout(bound))
	if err := r.Reload(t.Context(), "srv", RouteConfig{Enabled: true, URL: late.URL}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	start := time.Now()
	if _, err := r.RawRequest(t.Context(), "srv", "", "tools/call", map[string]any{"name": "echo"}, 7); err == nil {
		t.Fatal("a downstream that withholds its headers must fail the call")
	}
	if elapsed := time.Since(start); elapsed > delayed/2 {
		t.Fatalf("call took %v, want it bounded by the configured %v request timeout, not by the downstream delay", elapsed, bound)
	}
}
