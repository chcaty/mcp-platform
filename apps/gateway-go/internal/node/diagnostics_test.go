package node

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/gateway/internal/config"
	"github.com/mcp-platform/gateway/internal/store"
)

type cancelAwareTaskStore struct {
	store.TaskStore
	stopped chan struct{}
}

func (s *cancelAwareTaskStore) CountActiveByServer(ctx context.Context) (map[string]int, error) {
	select {
	case <-ctx.Done():
		close(s.stopped)
		return nil, ctx.Err()
	case <-time.After(200 * time.Millisecond):
		return nil, nil
	}
}

func TestMetricsTaskQueryUsesRequestContext(t *testing.T) {
	n := newTestNode(t, nil)
	taskStore := &cancelAwareTaskStore{TaskStore: store.NewMemoryTaskStore(), stopped: make(chan struct{})}
	n.tasks = taskStore
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	n.serveMetrics(ctx, httptest.NewRecorder())
	select {
	case <-taskStore.stopped:
	default:
		t.Fatal("task count query did not observe canceled scrape context")
	}
}

// --- health / misc endpoints ----------------------------------------------

func TestServeHealthEndpoints(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)

	w := doServe(t, n, http.MethodGet, "/health/live", "", nil)
	if w.Code != http.StatusOK || decodeJSON(t, w)["status"] != "ok" {
		t.Fatalf("/health/live = %d %s", w.Code, w.Body.String())
	}

	// Not ready before any route snapshot exists.
	w = doServe(t, n, http.MethodGet, "/health/ready", "", nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("/health/ready before snapshot = %d, want 503", w.Code)
	}

	setDocument(n, nil)
	w = doServe(t, n, http.MethodGet, "/health/ready", "", nil)
	if w.Code != http.StatusOK || decodeJSON(t, w)["status"] != "ready" {
		t.Fatalf("/health/ready = %d %s", w.Code, w.Body.String())
	}
	w = doServe(t, n, http.MethodGet, "/health", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("/health = %d", w.Code)
	}
}

// TestServeReadinessReportsDraining pins the drain contract: a terminating
// replica keeps serving but must leave Endpoints, while liveness stays green so
// the pod is not restarted before the drain finishes.
func TestServeReadinessReportsDraining(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	setDocument(n, nil)
	if w := doServe(t, n, http.MethodGet, "/health/ready", "", nil); w.Code != http.StatusOK {
		t.Fatalf("/health/ready before drain = %d", w.Code)
	}
	n.Drain(context.Background())
	w := doServe(t, n, http.MethodGet, "/health/ready", "", nil)
	if w.Code != http.StatusServiceUnavailable || decodeJSON(t, w)["status"] != "draining" {
		t.Fatalf("/health/ready while draining = %d %s", w.Code, w.Body.String())
	}
	if w := doServe(t, n, http.MethodGet, "/health/live", "", nil); w.Code != http.StatusOK {
		t.Fatalf("/health/live while draining = %d", w.Code)
	}
}

func TestDrainWaitsForTheConfiguredDelay(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, func(cfg *config.Config) { cfg.ShutdownDrain = 50 * time.Millisecond })
	started := time.Now()
	n.Drain(context.Background())
	if elapsed := time.Since(started); elapsed < 50*time.Millisecond {
		t.Fatalf("Drain returned after %v, want at least the configured 50ms", elapsed)
	}
}

func TestDrainStopsWaitingWhenTheContextEnds(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, func(cfg *config.Config) { cfg.ShutdownDrain = time.Hour })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	n.Drain(ctx)
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("Drain ignored the canceled context: %v", elapsed)
	}
}

// TestRoutingTable pins which path reaches which surface, including the paths
// that must NOT match. The standalone endpoints moved from a chain of
// `if path == ...` inside the request pipeline onto ServeMux patterns, and the
// two do not fail the same way: a wrong prefix is a 404 in both, but a wrong
// method is answered by the pattern that matched, and a pattern without a
// trailing slash never matches its subtree.
//
// Every case here was checked against the pre-refactor behavior, so this test
// documents the routing contract rather than the current implementation.
func TestRoutingTable(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, func(c *config.Config) {
		c.ManagerToken = "ctrl-secret"
		c.MetricsEnabled = true
	})
	setDocument(n, nil)

	cases := []struct {
		method string
		path   string
		status int
		why    string
	}{
		// Health: liveness never depends on a snapshot, readiness does.
		{http.MethodGet, "/health/live", http.StatusOK, "liveness is served without a snapshot"},
		{http.MethodGet, "/health", http.StatusOK, "readiness alias"},
		{http.MethodGet, "/health/ready", http.StatusOK, "readiness with a snapshot"},
		// A pattern without a trailing slash does not match its subtree, and the
		// value of a health check is that an unexpected path is loud, not routed
		// to the nearest handler.
		{http.MethodGet, "/health/", http.StatusNotFound, "subtree of /health is not matched"},
		{http.MethodGet, "/healthz", http.StatusNotFound, "prefix must not match"},

		// Control status is token-guarded; both methods hit the same handler.
		{http.MethodGet, "/internal/control-status", http.StatusUnauthorized, "missing credential"},
		{http.MethodPost, "/internal/control-status", http.StatusUnauthorized, "no method guard, still guarded by token"},

		// Metrics is enabled here and has no method guard, exactly as before the
		// refactor: the exposition is read-only and scrapers may use either.
		{http.MethodGet, "/metrics", http.StatusOK, "enabled"},
		{http.MethodPost, "/metrics", http.StatusOK, "no method guard on metrics"},
		{http.MethodGet, "/metrics/", http.StatusNotFound, "subtree of /metrics is not matched"},
		{http.MethodGet, "/metrics/extra", http.StatusNotFound, "subtree of /metrics is not matched"},

		// The MCP surface is the catch-all; its own 404 for a non-MCP path is
		// what an unknown URL ends up in.
		{http.MethodGet, "/nope", http.StatusNotFound, "unmatched path falls to the MCP handler"},
	}

	for _, tc := range cases {
		w := doServe(t, n, tc.method, tc.path, "", nil)
		if w.Code != tc.status {
			t.Errorf("%s %s = %d, want %d (%s)", tc.method, tc.path, w.Code, tc.status, tc.why)
		}
	}
}

// TestRoutingTableMetricsDisabled pins that disabling metrics closes the
// endpoint with the same 404 an unknown path gets, rather than revealing that
// the path exists.
func TestRoutingTableMetricsDisabled(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, func(c *config.Config) { c.MetricsEnabled = false })
	w := doServe(t, n, http.MethodGet, "/metrics", "", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("disabled /metrics = %d, want 404", w.Code)
	}
}

func TestServeUnknownPathIs404(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	w := doServe(t, n, http.MethodGet, "/nope", "", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
}

func TestServeControlStatus(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	w := doServe(t, n, http.MethodGet, "/internal/control-status", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("control-status without token = %d, want 200", w.Code)
	}
	if _, ok := decodeJSON(t, w)["revision"]; !ok {
		t.Fatalf("control-status body = %s", w.Body.String())
	}

	n2 := newTestNode(t, func(c *config.Config) { c.ManagerToken = "ctrl-secret" })
	w = doServe(t, n2, http.MethodGet, "/internal/control-status", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("control-status without credential = %d, want 401", w.Code)
	}
	w = doServe(t, n2, http.MethodGet, "/internal/control-status", "",
		http.Header{"Authorization": []string{"Bearer ctrl-secret"}})
	if w.Code != http.StatusOK {
		t.Fatalf("control-status with credential = %d, want 200", w.Code)
	}
}

func TestServeMetrics(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	registerServer(t, n, "srv-1", downstream, true)
	n.taskListenReads.Store(4)
	n.taskListenReadErrors.Store(1)
	n.taskListenRejected.Store(2)

	w := doServe(t, n, http.MethodGet, "/metrics", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("metrics = %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/plain") {
		t.Fatalf("metrics content-type = %q", ct)
	}
	body := w.Body.String()
	for _, want := range []string{
		"mcp_gateway_up 1",
		"mcp_task_listen_active 0",
		"mcp_task_listen_reads_total 4",
		"mcp_task_listen_read_errors_total 1",
		"mcp_task_listen_rejected_total 2",
		"mcp_gateway_task_store_enabled 1",
		`mcp_gateway_route_revision_info{revision="0"} 1`,
		// The explicit zero is the point: a series that vanishes together with
		// the last task leaves the HPA fetching nothing and stuck at its size.
		`mcp_active_tasks{server_id="srv-1"} 0`,
		`mcp_server_ready_replicas{server_id="srv-1"} 1`,
		`mcp_server_downstream_connected{server_id="srv-1"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics output missing %q:\n%s", want, body)
		}
	}
	// Without a task store the autoscaler signal must be absent, not
	// zero: "no store" is not "no queue".
	noStore := newTestNode(t, func(c *config.Config) { c.TaskStoreEnabled = false })
	noStoreDownstream := newFakeDownstream(t)
	registerServer(t, noStore, "srv-1", noStoreDownstream, true)
	body = doServe(t, noStore, http.MethodGet, "/metrics", "", nil).Body.String()
	if !strings.Contains(body, "mcp_gateway_task_store_enabled 0") {
		t.Fatalf("task store flag missing:\n%s", body)
	}
	if strings.Contains(body, "mcp_active_tasks") {
		t.Fatalf("mcp_active_tasks must be omitted without a task store:\n%s", body)
	}

	n2 := newTestNode(t, func(c *config.Config) { c.MetricsEnabled = false })
	w = doServe(t, n2, http.MethodGet, "/metrics", "", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("disabled metrics = %d, want 404", w.Code)
	}
}
