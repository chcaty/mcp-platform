package taskstore

import (
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/routetarget"
)

func TestInputRequiredRemainsActiveAndIsSwept(t *testing.T) {
	t.Parallel()
	for _, sweep := range []string{"pod", "server"} {
		t.Run(sweep, func(t *testing.T) {
			ctx := t.Context()
			store := NewMemory()
			record := newRecord(t, "task", "server", contracts.TaskStatusInputRequired)
			record.PodID = "pod"
			if err := store.Set(ctx, record); err != nil {
				t.Fatal(err)
			}
			byServer, err := store.CountActiveByServer(ctx)
			if err != nil || byServer["server"] != 1 {
				t.Fatalf("input task absent from server load: %+v, %v", byServer, err)
			}
			byPod, err := store.CountActiveByPod(ctx)
			if err != nil || byPod[routetarget.Replica{ServerID: "server", PodID: "pod"}] != 1 {
				t.Fatalf("input task absent from pod load: %+v, %v", byPod, err)
			}
			var failed int
			if sweep == "pod" {
				failed, err = store.FailTasksOnPods(ctx, "server", []string{"pod"}, time.Now(), "gone")
			} else {
				failed, err = store.FailTasksForServer(ctx, "server", "gone")
			}
			if err != nil || failed != 1 {
				t.Fatalf("input task was not swept: %d, %v", failed, err)
			}
			if err := store.UpdateStatus(ctx, "task", "server", Update{Status: contracts.TaskStatusWorking}); err != nil {
				t.Fatal(err)
			}
			record, err = store.Get(ctx, "task", "server")
			if err != nil || record.Status != contracts.TaskStatusFailed {
				t.Fatalf("stale poll revived orphan: %+v, %v", record, err)
			}
		})
	}
}
