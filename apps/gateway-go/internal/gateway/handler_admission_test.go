package gateway

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/mcp-platform/gateway/internal/admission"
)

// admissionStub is a scriptable gateway.AdmissionPort.
type admissionStub struct {
	verdicts []*admission.Verdict
	err      error

	mu    sync.Mutex
	calls []string
	kinds []admission.Kind
	// releases counts how often a granted reservation was handed back.
	releases int
}

func (s *admissionStub) Admit(_ context.Context, serverID string, kind admission.Kind) (*admission.Verdict, error) {
	s.mu.Lock()
	s.calls = append(s.calls, serverID)
	s.kinds = append(s.kinds, kind)
	index := len(s.calls) - 1
	s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	if index >= len(s.verdicts) {
		return &admission.Verdict{Allowed: true}, nil
	}
	verdict := s.verdicts[index]
	if verdict.Release != nil {
		wrapped := verdict.Release
		verdict.Release = func() {
			s.mu.Lock()
			s.releases++
			s.mu.Unlock()
			wrapped()
		}
	}
	return verdict, nil
}

func (s *admissionStub) snapshot() (calls []string, kinds []admission.Kind, releases int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.calls...), append([]admission.Kind(nil), s.kinds...), s.releases
}

// TestAdmissionRejectionIsRetryableAndNotForwarded pins the saturation contract.
//
// A rejected call must never reach the downstream server, and the caller has to
// be able to tell "the platform is busy" from "your request was wrong": a bare
// error looks like a platform fault and tends to be retried blindly or reported
// as a failure.
func TestAdmissionRejectionIsRetryableAndNotForwarded(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	stub := &admissionStub{verdicts: []*admission.Verdict{{
		Allowed: false, InFlight: 4, Capacity: 4, RetryAfterMs: 1500,
	}}}
	h, _ := newHarnessWithOptions(t, downstream, allAccess, WithAdmission(stub))

	code, env := doServe(t, h, "tools/call",
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"echo"}}`,
		testUser(), "req-admission", "srv-1")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	assertEnvelope(t, env, 7)
	failure, ok := env["error"].(map[string]any)
	if !ok {
		t.Fatalf("a saturated call must fail: %#v", env)
	}
	if failure["code"] != float64(-32000) {
		t.Fatalf("code = %v, want the overloaded code", failure["code"])
	}
	if message, _ := failure["message"].(string); !strings.Contains(message, "saturated (4/4 in flight)") {
		t.Fatalf("message = %q, want the saturation detail", message)
	}
	data, _ := failure["data"].(map[string]any)
	if data["retryable"] != true || data["retryAfterMs"] != float64(1500) ||
		data["serverId"] != "srv-1" || data["inFlight"] != float64(4) || data["capacity"] != float64(4) {
		t.Fatalf("data = %#v, want the retryable verdict", data)
	}
	if len(downstream.seen("tools/call")) != 0 {
		t.Fatalf("a rejected call must not reach the server: %v", downstream.seen("tools/call"))
	}
}

// TestAdmissionGrantsTheCallAndReleasesTheReservation pins the allowed path and
// that the reservation is handed back exactly once: it covers the window before
// the replica reservation exists, and holding it longer would count the same
// call twice.
func TestAdmissionGrantsTheCallAndReleasesTheReservation(t *testing.T) {
	t.Parallel()
	stub := &admissionStub{}
	h, _ := newHarnessWithOptions(t, newFakeDownstream(t), allAccess, WithAdmission(stub))

	if _, env := doServe(t, h, "tools/call",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`,
		testUser(), "req-admission", "srv-1"); env["error"] != nil {
		t.Fatalf("call failed: %#v", env["error"])
	}
	calls, kinds, releases := stub.snapshot()
	if len(calls) != 1 || calls[0] != "srv-1" {
		t.Fatalf("admitted %v, want one call for srv-1", calls)
	}
	if kinds[0] != admission.KindSync {
		t.Fatalf("kind = %q, want sync for an ordinary tool call", kinds[0])
	}
	if releases != 0 {
		t.Fatalf("releases = %d, want none for a verdict without a release", releases)
	}

	granting := &admissionStub{verdicts: []*admission.Verdict{{Allowed: true, Release: func() {}}}}
	h, _ = newHarnessWithOptions(t, newFakeDownstream(t), allAccess, WithAdmission(granting))
	if _, env := doServe(t, h, "tools/call",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`,
		testUser(), "req-admission", "srv-1"); env["error"] != nil {
		t.Fatalf("call failed: %#v", env["error"])
	}
	if _, _, releases := granting.snapshot(); releases != 1 {
		t.Fatalf("releases = %d, want the granted reservation returned exactly once", releases)
	}
}

// TestAdmissionDecisionFailureIsNotASaturation pins the two failure modes apart:
// the controller itself failing is a platform fault (-32603), not "busy, retry
// me" (-32000).
func TestAdmissionDecisionFailureIsNotASaturation(t *testing.T) {
	t.Parallel()
	stub := &admissionStub{err: errors.New("controller is closed")}
	h, _ := newHarnessWithOptions(t, newFakeDownstream(t), allAccess, WithAdmission(stub))

	_, env := doServe(t, h, "tools/call",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`,
		testUser(), "req-admission", "srv-1")
	failure, ok := env["error"].(map[string]any)
	if !ok {
		t.Fatalf("a failed admission decision must fail the call: %#v", env)
	}
	if failure["code"] != float64(-32603) {
		t.Fatalf("code = %v, want the internal-error code", failure["code"])
	}
	if message, _ := failure["message"].(string); !strings.Contains(message, "controller is closed") {
		t.Fatalf("message = %q, want the cause", message)
	}
}
