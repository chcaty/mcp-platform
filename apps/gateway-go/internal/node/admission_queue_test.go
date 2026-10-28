package node

import (
	"context"
	"testing"
	"time"

	"github.com/mcp-platform/gateway/internal/admission"
	"github.com/mcp-platform/gateway/internal/config"
)

func TestReplicaCompletionWakesQueuedCalls(t *testing.T) {
	n := newTestNode(t, func(cfg *config.Config) {
		cfg.AdmissionMode = "enforce"
		cfg.AdmissionMaxInFlight = 1
		cfg.AdmissionSyncWaitMs = 2000
	})
	registerServerWithReplica(t, n, "srv-1", newFakeDownstream(t))
	pod := n.selectPod("srv-1")
	if pod == "" {
		t.Fatal("replica did not reserve a slot")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan *admission.Verdict, 1)
	go func() { verdict, _ := n.Admit(ctx, "srv-1", admission.KindSync); result <- verdict }()
	awaitMaintenance(t, func() bool { return n.admissionCtrl.Counters().Waiting["srv-1"] == 1 })
	n.releasePod("srv-1", pod)
	select {
	case verdict := <-result:
		if verdict == nil || !verdict.Allowed {
			t.Fatalf("queued call was not admitted: %+v", verdict)
		}
		if verdict.Release != nil {
			verdict.Release()
		}
	case <-time.After(250 * time.Millisecond):
		cancel()
		verdict := <-result
		if verdict.Release != nil {
			verdict.Release()
		}
		t.Fatal("replica completion did not wake the admission queue")
	}
}
