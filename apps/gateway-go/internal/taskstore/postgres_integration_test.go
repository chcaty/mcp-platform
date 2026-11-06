package taskstore

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/routetarget"
)

func TestPostgresTaskOwnershipAndReplicaScope(t *testing.T) {
	dsn := os.Getenv("GATEWAY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_POSTGRES_DSN is not set")
	}
	ctx := t.Context()
	schema := fmt.Sprintf("gw_task_test_%x", time.Now().UnixNano())
	store, err := NewPostgres(ctx, dsn, schema+".task_record", true)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	defer func() {
		if _, err := store.pool.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	}()

	for _, server := range []string{"a", "b"} {
		record := newRecord(t, "task", server, contracts.TaskStatusWorking)
		record.PodID = "worker"
		record.OwnerHash = strings.Repeat("01", 32)
		if err := store.Set(ctx, record); err != nil {
			t.Fatal(err)
		}
	}
	counts, err := store.CountActiveByPod(ctx)
	if err != nil || len(counts) != 2 {
		t.Fatalf("active tasks by replica = %v, %v", counts, err)
	}
	for _, server := range []string{"a", "b"} {
		if counts[routetarget.Replica{ServerID: server, PodID: "worker"}] != 1 {
			t.Fatalf("incorrect load for service %s: %v", server, counts)
		}
	}
	departedAt := time.Now()
	fresh := newRecord(t, "new-task", "a", contracts.TaskStatusWorking)
	fresh.PodID = "worker"
	fresh.OwnerHash = strings.Repeat("01", 32)
	fresh.UpdatedAt = departedAt.Add(time.Second).UTC().Format(time.RFC3339Nano)
	if err := store.Set(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	if failed, err := store.FailTasksOnPods(ctx, "a", []string{"worker"}, departedAt, "departed"); err != nil || failed != 1 {
		t.Fatalf("failed tasks = %d, %v", failed, err)
	}
	for id, status := range map[string]string{"task": contracts.TaskStatusFailed, "new-task": contracts.TaskStatusWorking} {
		record, err := store.Get(ctx, id, "a")
		if err != nil || record == nil || record.Status != status {
			t.Fatalf("service a task %s = %+v, %v; want %s", id, record, err, status)
		}
	}
	record, err := store.Get(ctx, "task", "b")
	if err != nil || record == nil || record.Status != contracts.TaskStatusWorking {
		t.Fatalf("unrelated service task = %+v, %v", record, err)
	}
	// V1 tasks/list filters downstream tasks without a matching ownership row.
	if record, err := store.Get(ctx, "untracked", "a"); err != nil || record != nil {
		t.Fatalf("missing ownership record = %+v, %v", record, err)
	}
}
