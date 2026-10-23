package gateway

import (
	"testing"
	"time"
)

func TestToolCallObserverRecordsRoutedCalls(t *testing.T) {
	downstream := newFakeDownstream(t)
	_, reg := newHarness(t, downstream, allAccess)
	type call struct {
		serverID, tool, status string
		duration               time.Duration
	}
	var observed []call
	h := New(reg, mustAuditWriter(t), allAccess, WithToolCallObserver(func(serverID, tool, status string, duration time.Duration) {
		observed = append(observed, call{serverID, tool, status, duration})
	}))
	_, success := doServe(t, h, "tools/call", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, testUser(), "r1", "srv-1")
	if success["error"] != nil {
		t.Fatalf("tool call failed: %#v", success)
	}
	_, denied := doServe(t, h, "tools/call", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"unknown"}}`, testUser(), "r2", "srv-1")
	if denied["error"] == nil {
		t.Fatalf("unknown tool should fail: %#v", denied)
	}
	if len(observed) != 1 || observed[0].serverID != "srv-1" || observed[0].tool != "echo" || observed[0].status != "success" || observed[0].duration < 0 {
		t.Fatalf("unexpected observations: %+v", observed)
	}
}
