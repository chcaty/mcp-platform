package mcpconformance

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRawSessionIDReleasesSessionAfterCallerCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var deletes atomic.Int64
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			if r.Header.Get("Mcp-Session-Id") != "owned-session" || r.Header.Get("Mcp-Protocol-Version") != "2025-11-25" {
				t.Errorf("cleanup lost session identity or protocol version: %v", r.Header)
			}
			deletes.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Mcp-Session-Id", "owned-session")
		w.WriteHeader(http.StatusOK)
	}))
	defer endpoint.Close()
	client := &http.Client{Transport: cancelSessionProbeTransport{endpoint.Client().Transport, cancel}}
	check := checkRawSessionID(ctx, client, endpoint.URL, "2025-11-25")
	if check.Status != "SUCCESS" || !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("probe did not observe a successful session before cancellation: check = %+v, context = %v", check, ctx.Err())
	}
	if deletes.Load() != 1 {
		t.Fatalf("created session leaked after caller canceled: DELETE count = %d", deletes.Load())
	}
}

type cancelSessionProbeTransport struct {
	http.RoundTripper
	cancel context.CancelFunc
}

func (transport cancelSessionProbeTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := transport.RoundTripper.RoundTrip(request)
	if err == nil && request.Method == http.MethodPost {
		response.Body = cancelSessionProbeBody{response.Body, transport.cancel}
	}
	return response, err
}

type cancelSessionProbeBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (body cancelSessionProbeBody) Close() error {
	defer body.cancel()
	return body.ReadCloser.Close()
}

func TestRawSessionIDRejectsFailedInitialize(t *testing.T) {
	for _, sessionID := range []string{"", "unexpected-session"} {
		t.Run("session="+sessionID, func(t *testing.T) {
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				w.Header().Set("Mcp-Session-Id", sessionID)
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer endpoint.Close()
			check := checkRawSessionID(t.Context(), endpoint.Client(), endpoint.URL, "2025-11-25")
			if check.Status != "FAILURE" || !strings.Contains(check.ErrorMessage, "500") {
				t.Fatalf("failed initialize reported as optional or valid session: %+v", check)
			}
		})
	}
}

func TestLegacyInitializeChecksSessionHeaderOverHTTP(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "legacy-initialize", Version: "1"},
		&mcp.ServerOptions{SupportedProtocolVersions: []string{"2025-11-25"}})
	endpoint := httptest.NewServer(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server }, nil,
	))
	defer endpoint.Close()
	checks := RunLegacyInitialize(t.Context(), endpoint.URL, "2025-11-25", endpoint.Client())
	if len(checks) != 2 {
		t.Fatalf("checks = %+v", checks)
	}
	for _, check := range checks {
		if check.Status != "SUCCESS" || len(check.SpecReferences) == 0 {
			t.Errorf("initialize check = %+v", check)
		}
	}
}

func TestVisibleASCIIRejectsSpacesControlsAndUnicode(t *testing.T) {
	for _, tc := range []struct {
		value string
		valid bool
	}{
		{"abc!~", true}, {"bad id", false}, {"bad\n", false}, {"é", false},
	} {
		if got := visibleASCIIError(tc.value) == nil; got != tc.valid {
			t.Errorf("visibleASCII(%q) valid = %v, want %v", tc.value, got, tc.valid)
		}
	}
}
