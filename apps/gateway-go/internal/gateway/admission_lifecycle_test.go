package gateway

import (
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/gateway/internal/admission"
)

func TestSingleURLCallRetainsAdmissionUntilItCompletes(t *testing.T) {
	downstream := newFakeDownstream(t)
	entered, proceed := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(proceed) })
	downstream.setToolCall(func(map[string]any) map[string]any {
		close(entered)
		<-proceed
		return map[string]any{"content": []any{}}
	})
	stub := &admissionStub{verdicts: []*admission.Verdict{{Allowed: true, Release: func() {}}}}
	h, _ := newHarnessWithOptions(t, downstream, allAccess, WithAdmission(stub))
	done := make(chan struct{})
	var response map[string]any
	go func() {
		_, response = doServe(t, h, "tools/call", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, testUser(), "admission", "srv-1")
		close(done)
	}()
	t.Cleanup(func() { unblock(); <-done })
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("downstream call did not begin")
	}
	if _, _, releases := stub.snapshot(); releases != 0 {
		t.Fatalf("single-URL call released admission while still running: %d", releases)
	}
	unblock()
	select {
	case <-done:
		if response["error"] != nil {
			t.Fatalf("call failed: %v", response["error"])
		}
	case <-time.After(5 * time.Second):
		t.Fatal("call did not complete")
	}
	if _, _, releases := stub.snapshot(); releases != 1 {
		t.Fatalf("completed call released admission %d times", releases)
	}
}
