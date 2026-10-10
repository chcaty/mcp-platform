package registry

import (
	"context"
	"strings"
	"testing"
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
