package gatewaynodes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestProbeGatewayNodesPreservesOrderAndRetriesReadinessAlias(t *testing.T) {
	ready := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ready"}`))
	}))
	t.Cleanup(ready.Close)

	var readinessCalls atomic.Int32
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health/ready" {
			readinessCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok"}`))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(fallback.Close)

	statuses := ProbeGatewayNodes(context.Background(), []GatewayNodeInput{
		{ID: "fallback", URL: fallback.URL},
		{ID: "invalid", URL: "not-a-url"},
		{ID: "ready", URL: ready.URL},
	}, 1000)
	if len(statuses) != 3 {
		t.Fatalf("statuses = %+v, want three results", statuses)
	}
	for index, want := range []struct{ id, status string }{
		{"fallback", "ok"}, {"invalid", "error"}, {"ready", "ok"},
	} {
		if statuses[index].ID != want.id || statuses[index].Status != want.status {
			t.Fatalf("statuses[%d] = %+v, want %s/%s", index, statuses[index], want.id, want.status)
		}
	}
	if readinessCalls.Load() != 1 {
		t.Fatalf("readiness alias calls = %d, want 1", readinessCalls.Load())
	}
	if statuses[1].Error == "" {
		t.Fatal("invalid node must report a reason")
	}
}
