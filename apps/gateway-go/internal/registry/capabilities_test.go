package registry

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestDiscoveryFailureMarksTheServerErrored pins the failure semantics of
// capability discovery.
//
// A downstream that advertises `tools` and then fails `tools/list` is broken, not
// empty. Discovery used to log a warning and record zero capabilities while the
// server stayed `connected`, so the platform presented a server that cannot list
// anything as one that lists nothing — and routed calls to it. The Node Gateway
// marks it errored: its discoverCapabilities runs inside the connect try-block.
func TestDiscoveryFailureMarksTheServerErrored(t *testing.T) {
	fake := newFakeMCP(t)
	fake.tools = nil
	fake.setRPCOverride(func(method string, _ any, _ map[string]any) (any, *jsonRPCError, string) {
		if method == "tools/list" {
			return nil, &jsonRPCError{Code: -32603, Message: "listing exploded"}, ""
		}
		return nil, nil, ""
	})

	r := New()
	if err := r.Reload(context.Background(), "srv", RouteConfig{
		URL: fake.srv.URL, Transport: "http", Enabled: true, DisplayName: "srv",
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	snapshot := r.Get("srv")
	if snapshot == nil {
		t.Fatal("the server disappeared from the registry")
	}
	if snapshot.Status != StatusError {
		t.Fatalf("status = %q, want %q for a server that cannot list what it advertises", snapshot.Status, StatusError)
	}
	if !strings.Contains(snapshot.Error, "capability discovery failed") {
		t.Fatalf("error = %q, want it to name the discovery failure", snapshot.Error)
	}
	if len(snapshot.Tools) != 0 {
		t.Fatalf("tools = %d, want none recorded from a failed listing", len(snapshot.Tools))
	}
}

func TestInitializeChecksSupportedProtocolVersion(t *testing.T) {
	versions := append(mcp.SupportedProtocolVersions(), "", "2099-01-01")
	for _, version := range versions {
		t.Run("version="+version, func(t *testing.T) {
			fake := newFakeMCP(t)
			fake.initBody = fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":%q,"capabilities":{"tools":{}},"serverInfo":{"name":"fake","version":"1"}}}`, version)
			r := New()
			t.Cleanup(r.CloseAll)
			err := r.Reload(t.Context(), "server", RouteConfig{URL: fake.srv.URL, Enabled: true})
			if version == "" || version == "2099-01-01" {
				if err == nil || r.Get("server").Status != StatusError {
					t.Fatalf("unsupported version %q accepted: snapshot=%+v, err=%v", version, r.Get("server"), err)
				}
				if len(fake.requestsFor("notifications/initialized")) != 0 {
					t.Fatal("initialized sent after an unsupported handshake")
				}
				return
			}
			if err != nil || r.Get("server").Status != StatusConnected {
				t.Fatalf("supported version %q rejected: %v", version, err)
			}
		})
	}
}

func TestReloadRetriesFailedInitializedNotification(t *testing.T) {
	fake := newFakeMCP(t)
	var allow atomic.Bool
	var notifications, deleted atomic.Int64
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodDelete {
			deleted.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		method := req.Header.Get("Mcp-Method")
		if method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "pending-session")
		}
		if method == "notifications/initialized" {
			notifications.Add(1)
			if !allow.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		}
		fake.handle(w, req)
	}))
	t.Cleanup(endpoint.Close)
	r := New()
	t.Cleanup(r.CloseAll)
	cfg := RouteConfig{URL: endpoint.URL, Enabled: true}
	if err := r.Reload(t.Context(), "server", cfg); err == nil || r.Get("server").Status != StatusError {
		t.Fatalf("failed initialization published as healthy: %v", err)
	}
	if deleted.Load() != 1 {
		t.Fatalf("failed session was not terminated: DELETE count=%d", deleted.Load())
	}
	allow.Store(true)
	for range 2 {
		if err := r.Reload(t.Context(), "server", cfg); err != nil {
			t.Fatal(err)
		}
	}
	if snapshot := r.Get("server"); snapshot.Status != StatusConnected || len(snapshot.Tools) == 0 {
		t.Fatalf("healthy peer not reinitialized: %+v", snapshot)
	}
	if got := len(fake.requestsFor("initialize")); got != 2 || notifications.Load() != 2 {
		t.Fatalf("initialize=%d notifications=%d; expected one failure, one retry, then reuse", got, notifications.Load())
	}
	// The retained working session must still handle calls after repeated reloads.
	if _, err := r.RawRequest(t.Context(), "server", "", "tools/call", map[string]any{"name": "echo"}, 8); err != nil {
		t.Fatal(err)
	}
}

// TestUnadvertisedListingFailureIsTolerated is the control: a peer that never
// claimed a capability may answer "method not found", which is conformant and must
// not mark it broken. Such a group is still queried (this build always did), so
// the only difference is that its failure stays silent.
func TestUnadvertisedListingFailureIsTolerated(t *testing.T) {
	fake := newFakeMCP(t)
	fake.setRPCOverride(func(method string, _ any, _ map[string]any) (any, *jsonRPCError, string) {
		if method == "prompts/list" {
			return nil, &jsonRPCError{Code: -32601, Message: "Method not found"}, ""
		}
		return nil, nil, ""
	})

	r := New()
	if err := r.Reload(context.Background(), "srv", RouteConfig{
		URL: fake.srv.URL, Transport: "http", Enabled: true, DisplayName: "srv",
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	snapshot := r.Get("srv")
	if snapshot == nil {
		t.Fatal("the server disappeared from the registry")
	}
	if snapshot.Status != StatusConnected {
		t.Fatalf("status = %q, want %q: an unadvertised group may 404", snapshot.Status, StatusConnected)
	}
	if len(snapshot.Tools) == 0 {
		t.Fatal("the advertised tools were not discovered")
	}
}
