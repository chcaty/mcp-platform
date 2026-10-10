package node

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/identity"
	"github.com/mcp-platform/gateway/internal/admission"
	"github.com/mcp-platform/gateway/internal/config"
	"github.com/mcp-platform/gateway/internal/registry"
)

// TestStatelessCallsSpreadAcrossReplicas pins GATEWAY_SPREAD_STATELESS_CALLS.
//
// Every call used to go through the node's default connection — the first
// replica it dialed — so the replicas an HPA had just scaled out received none of
// the traffic they were scaled for.
func TestStatelessCallsSpreadAcrossReplicas(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	primary := newFakeDownstream(t)
	replica := newFakeDownstream(t)

	document := &contracts.RoutesDocument{
		Version:      1,
		ClaimMapping: identity.DefaultClaimMapping(),
		Grants:       allAccess(),
		Servers: map[string]contracts.RouteServerEntry{
			"srv-1": {
				DisplayName: "srv-1", URL: primary.srv.URL, Transport: "http", Expose: true,
				Pods: []contracts.RoutePodEntry{
					{PodID: "pod-a", URL: primary.srv.URL, Status: "ready"},
					{PodID: "pod-b", URL: replica.srv.URL, Status: "ready"},
				},
			},
		},
	}
	if err := n.applySnapshot(document); err != nil {
		t.Fatalf("applySnapshot: %v", err)
	}

	// Enough calls that P2C must reach both replicas.
	for index := 0; index < 40; index++ {
		w := doServe(t, n, http.MethodPost, "/mcp/srv-1",
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("call %d status = %d", index, w.Code)
		}
	}
	// Only tool calls count: the handshake and capability discovery dial every
	// published replica regardless of spreading.
	if len(replica.seenMethod("tools/call")) == 0 {
		t.Fatal("the second replica received no tool calls: stateless spreading is not wired")
	}
	// Every reservation is returned, so a replica's load view cannot drift and
	// the less-loaded choice keeps meaning something.
	total := int64(0)
	for _, pod := range n.reg.Get("srv-1").Pods {
		total += n.reg.InFlightFor(pod.PodID)
	}
	if total != 0 {
		t.Fatalf("in-flight after the calls = %d, want 0 (a reservation leaked)", total)
	}
}

// TestStatelessSpreadingCanBeDisabled is the control: with spreading off every
// call must use the default connection, which is what a stateful MCP needs.
func TestStatelessSpreadingCanBeDisabled(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, func(c *config.Config) { c.SpreadStatelessCalls = false })
	primary := newFakeDownstream(t)
	replica := newFakeDownstream(t)

	document := &contracts.RoutesDocument{
		Version:      1,
		ClaimMapping: identity.DefaultClaimMapping(),
		Grants:       allAccess(),
		Servers: map[string]contracts.RouteServerEntry{
			"srv-1": {
				DisplayName: "srv-1", URL: primary.srv.URL, Transport: "http", Expose: true,
				Pods: []contracts.RoutePodEntry{
					{PodID: "pod-a", URL: primary.srv.URL, Status: "ready"},
					{PodID: "pod-b", URL: replica.srv.URL, Status: "ready"},
				},
			},
		},
	}
	if err := n.applySnapshot(document); err != nil {
		t.Fatalf("applySnapshot: %v", err)
	}

	for index := 0; index < 20; index++ {
		doServe(t, n, http.MethodPost, "/mcp/srv-1",
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, nil)
	}
	if calls := len(replica.seenMethod("tools/call")); calls != 0 {
		t.Fatalf("spreading is disabled but the second replica saw %d tool calls", calls)
	}
}

// TestAdmissionEnforcesTheCeilingEndToEnd is the cross-seam test for
// backpressure: an operator sets GATEWAY_ADMISSION_MODE=enforce, the ceiling
// comes from the configuration, and a call over it is refused with a retryable
// error — before it reaches the server — while /metrics reports the rejection.
func TestAdmissionEnforcesTheCeilingEndToEnd(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, func(c *config.Config) {
		c.AdmissionMode = "enforce"
		c.AdmissionMaxInFlight = 1
		c.AdmissionSyncWaitMs = 0 // never queue: reject immediately
		c.AdmissionRetryAfterMs = 750
	})
	downstream := newFakeDownstream(t)
	// A published replica: SelectPod only reserves a slot for a real replica, and
	// admission is aimed at exactly these HPA-scaled routes.
	registerServerWithReplica(t, n, "srv-1", downstream)

	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`
	if first := doServe(t, n, http.MethodPost, "/mcp/srv-1", body, nil); first.Code != http.StatusOK {
		t.Fatalf("the first call status = %d", first.Code)
	}

	// Occupy the only slot the ceiling allows, the same way a concurrent call
	// does: SelectPod reserves it until ReleasePod runs.
	if pod := n.selectPod("srv-1"); pod == "" {
		t.Fatal("the published replica did not accept a reservation")
	}
	defer n.releasePod("srv-1", "pod-a")

	rejected := doServe(t, n, http.MethodPost, "/mcp/srv-1", body, nil)
	if rejected.Code != http.StatusOK {
		t.Fatalf("status = %d", rejected.Code)
	}
	var envelope map[string]any
	if err := json.Unmarshal(rejected.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	if envelope["error"] == nil {
		t.Fatalf("a call over the ceiling must be refused: %s", rejected.Body.String())
	}
	failure := envelope["error"].(map[string]any)
	if failure["code"] != float64(-32000) {
		t.Fatalf("code = %v, want the overloaded code", failure["code"])
	}
	// The refusal carries enough for the caller to back off.
	data, _ := failure["data"].(map[string]any)
	if data["retryable"] != true || data["retryAfterMs"] != float64(750) {
		t.Fatalf("data = %#v, want a retryable verdict", data)
	}

	// /metrics must report the mode and the rejection, or an operator cannot tell
	// admission is engaging before deciding to keep, tune or disable it.
	metricsRecorder := httptest.NewRecorder()
	n.serveMetrics(context.Background(), metricsRecorder)
	exposition := metricsRecorder.Body.String()
	if !strings.Contains(exposition, `mcp_gateway_admission_mode{mode="enforce"} 1`) {
		t.Fatalf("the admission mode is missing from /metrics:\n%s", exposition)
	}
	if !strings.Contains(exposition, "mcp_admission_rejected_total") {
		t.Fatalf("the rejection counter is missing from /metrics:\n%s", exposition)
	}
}

// TestAdmissionObserveModeCountsWithoutRejecting pins the other half of the mode
// contract: observe admits the call (the operator is evaluating the ceiling) and
// counts what enforce would have refused.
func TestAdmissionObserveModeCountsWithoutRejecting(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, func(c *config.Config) {
		c.AdmissionMode = "observe"
		c.AdmissionMaxInFlight = 1
		c.AdmissionSyncWaitMs = 0
	})
	downstream := newFakeDownstream(t)
	registerServerWithReplica(t, n, "srv-1", downstream)

	if pod := n.selectPod("srv-1"); pod == "" {
		t.Fatal("the published replica did not accept a reservation")
	}
	defer n.releasePod("srv-1", "pod-a")

	allowed := doServe(t, n, http.MethodPost, "/mcp/srv-1",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, nil)
	if allowed.Code != http.StatusOK {
		t.Fatalf("status = %d", allowed.Code)
	}
	var envelope map[string]any
	if err := json.Unmarshal(allowed.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	if envelope["error"] != nil {
		t.Fatalf("observe mode must still serve the call: %s", allowed.Body.String())
	}
	if len(downstream.seenMethod("tools/call")) == 0 {
		t.Fatal("the call never reached the server")
	}

	metricsRecorder := httptest.NewRecorder()
	n.serveMetrics(context.Background(), metricsRecorder)
	if !strings.Contains(metricsRecorder.Body.String(), "mcp_admission_would_reject_total") {
		t.Fatalf("observe mode must count what it would have refused:\n%s", metricsRecorder.Body.String())
	}
}

// TestAdmissionIsOffByDefault pins that the default configuration adds no
// admission series and refuses nothing: emitting a mode gauge would claim
// protection that is not in force.
func TestAdmissionIsOffByDefault(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	metricsRecorder := httptest.NewRecorder()
	n.serveMetrics(context.Background(), metricsRecorder)
	if exposition := metricsRecorder.Body.String(); strings.Contains(exposition, "mcp_gateway_admission_mode") {
		t.Fatalf("admission series must be absent while the mode is off:\n%s", exposition)
	}
}

// registerServerWithReplica publishes one named replica for a server, which is
// the shape SelectPod (and therefore admission) reserves a slot on.
func registerServerWithReplica(t *testing.T, n *Node, serverID string, downstream *fakeDownstream) {
	t.Helper()
	if err := n.reg.Reload(context.Background(), serverID, registry.RouteConfig{
		DisplayName: serverID, URL: downstream.srv.URL, Transport: "http", Expose: true, Enabled: true,
		Pods: []contracts.RoutePodEntry{{PodID: "pod-a", URL: downstream.srv.URL, Status: "ready"}},
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	setDocument(n, allAccess())
}

// TestAdmissionWaiterIsWokenByRelease is the cross-seam test for the queue: a
// second call over the ceiling waits instead of being refused, and the release of
// the first call admits it well inside the wait budget.
//
// It fails without the release → pump wiring: the queued caller then only ever
// sees its budget run out and is refused, which is exactly the defect the
// TypeScript comment on `beginSyncCall` warns about ("the wait budget would
// always run out to a rejection").
func TestAdmissionWaiterIsWokenByRelease(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, func(c *config.Config) {
		c.AdmissionMode = "enforce"
		c.AdmissionMaxInFlight = 1
		c.AdmissionSyncWaitMs = 5000 // long enough that only a wake can answer in time
		c.AdmissionMaxQueue = 8
	})
	downstream := newFakeDownstream(t)
	registerServerWithReplica(t, n, "srv-1", downstream)

	held, err := n.Admit(context.Background(), "srv-1", admission.KindSync)
	if err != nil {
		t.Fatalf("Admit: %v", err)
	}
	if !held.Allowed || held.Release == nil {
		t.Fatalf("the first call must take the only slot: %+v", held)
	}

	admitted := make(chan time.Duration, 1)
	go func() {
		start := time.Now()
		verdict, err := n.Admit(context.Background(), "srv-1", admission.KindSync)
		if err != nil || !verdict.Allowed {
			admitted <- -1
			return
		}
		verdict.Release()
		admitted <- time.Since(start)
	}()

	waitFor(t, func() bool { return n.admissionCtrl.Counters().Waiting["srv-1"] > 0 })

	start := time.Now()
	held.Release()

	select {
	case waited := <-admitted:
		if waited < 0 {
			t.Fatal("the queued call was refused instead of admitted after the slot was released")
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("the queued call was admitted %s after the release: the release did not wake it", elapsed)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the queued call never returned")
	}

	// The queue bookkeeping that the total cap reads must be back to zero.
	if waiting := n.admissionCtrl.Counters().Waiting["srv-1"]; waiting != 0 {
		t.Fatalf("waiters after the release = %d, want 0", waiting)
	}
}

// waitFor polls cond until true or the test deadline hits.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("condition not met within 3s")
}
