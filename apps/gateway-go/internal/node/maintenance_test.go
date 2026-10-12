package node

import (
	"context"
	"errors"
	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/store"
	"sync/atomic"
	"testing"
	"time"
)

type maintenanceTaskStore struct {
	store.TaskStore
	fail     atomic.Bool
	cleanups atomic.Int32
}

func (s *maintenanceTaskStore) CountActiveByServer(ctx context.Context) (map[string]int, error) {
	if s.fail.Load() {
		return nil, errors.New("database offline")
	}
	return s.TaskStore.CountActiveByServer(ctx)
}
func (s *maintenanceTaskStore) Cleanup(ctx context.Context) (int, error) {
	s.cleanups.Add(1)
	return s.TaskStore.Cleanup(ctx)
}

func awaitMaintenance(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("maintenance condition never became true")
}

func TestTaskMaintenanceRefreshesWithoutSnapshotAndRetainsLKG(t *testing.T) {
	n := newTestNode(t, nil)
	s := &maintenanceTaskStore{TaskStore: store.NewMemoryTaskStore()}
	n.tasks = s
	n.startMaintenanceWith(context.Background(), 10*time.Millisecond, 15*time.Millisecond, time.Hour)
	defer n.stopMaintenance(context.Background())
	record := &contracts.TaskRecord{TaskID: "t", SourceServerID: "s", Status: "working", ExpiresAt: time.Now().Add(time.Hour).Format(time.RFC3339Nano)}
	if err := s.Set(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	awaitMaintenance(t, func() bool { return n.taskLoadFor("s") == 1 })
	s.fail.Store(true)
	if err := s.UpdateStatus(t.Context(), "t", "s", store.TaskStoreUpdate{Status: "completed"}); err != nil {
		t.Fatal(err)
	}
	n.signalTaskChange()
	awaitMaintenance(t, func() bool { n.mu.RLock(); defer n.mu.RUnlock(); return n.taskLoadError != "" })
	if n.taskLoadFor("s") != 1 {
		t.Fatal("failed refresh erased cached load")
	}
	s.fail.Store(false)
	awaitMaintenance(t, func() bool { return n.taskLoadFor("s") == 0 })
	awaitMaintenance(t, func() bool { return s.cleanups.Load() >= 2 })
	if err := n.stopMaintenance(t.Context()); err != nil {
		t.Fatal(err)
	}
	count := s.cleanups.Load()
	time.Sleep(30 * time.Millisecond)
	if s.cleanups.Load() != count {
		t.Fatal("cleanup continued after shutdown")
	}
}

func TestTaskMaintenanceCoalescesLocalSignals(t *testing.T) {
	n := newTestNode(t, nil)
	n.startMaintenanceWith(context.Background(), time.Hour, time.Hour, time.Hour)
	defer n.stopMaintenance(context.Background())
	if err := n.tasks.Set(t.Context(), &contracts.TaskRecord{TaskID: "t", SourceServerID: "s", Status: "working", ExpiresAt: time.Now().Add(time.Hour).Format(time.RFC3339Nano)}); err != nil {
		t.Fatal(err)
	}
	for range 1000 {
		n.signalTaskChange()
	}
	awaitMaintenance(t, func() bool { return n.taskLoadFor("s") == 1 })
}
