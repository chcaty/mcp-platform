package node

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/contracts/identity"
	"github.com/mcp-platform/gateway/internal/config"
	"github.com/mcp-platform/gateway/internal/taskstore"
)

type failingSweepStore struct {
	taskstore.Store
	failures int
	attempts int
}

func (s *failingSweepStore) FailTasksOnPods(ctx context.Context, server string, pods []string, departedAt time.Time, reason string) (int, error) {
	s.attempts++
	if s.attempts <= s.failures {
		return 0, errors.New("temporary database failure")
	}
	return s.Store.FailTasksOnPods(ctx, server, pods, departedAt, reason)
}

func TestRetryDepartedPods(t *testing.T) {
	for _, tc := range []struct {
		name               string
		reappears          bool
		failures, attempts int
		status             string
	}{
		{"temporary error", false, 1, 2, contracts.TaskStatusFailed},
		{"same pod reappears", true, 1, 1, contracts.TaskStatusWorking},
		{"persistent error stops retrying", false, 100, 4, contracts.TaskStatusWorking},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := newTestNode(t, func(c *config.Config) { c.TaskOrphanGrace = 0 })
			store := &failingSweepStore{Store: n.tasks, failures: tc.failures}
			n.tasks = store
			downstream := newFakeDownstream(t)
			snapshot := func(withPod bool) {
				t.Helper()
				route := contracts.RouteServerEntry{URL: downstream.srv.URL, Transport: "http"}
				if withPod {
					route.Pods = []contracts.RoutePodEntry{{PodID: "worker", URL: downstream.srv.URL}}
				}
				doc := &contracts.RoutesDocument{Version: 1, ClaimMapping: identity.DefaultClaimMapping(),
					Servers: map[string]contracts.RouteServerEntry{"srv": route}}
				if err := n.applySnapshot(doc); err != nil {
					t.Fatal(err)
				}
			}
			snapshot(true)
			seedTaskRecord(t, n, "old", "srv", "worker", contracts.TaskStatusWorking, testUser(), nil)
			snapshot(false)
			if store.attempts != 1 {
				t.Fatalf("departure was not processed once: %d", store.attempts)
			}
			snapshot(tc.reappears)
			// This record could have been written by a sibling using a newer snapshot.
			seedTaskRecord(t, n, "new", "srv", "worker", contracts.TaskStatusWorking, testUser(), nil)
			for range 6 {
				n.sweepTaskOrphans(t.Context())
			}
			if store.attempts != tc.attempts {
				t.Errorf("cleanup attempts = %d; want %d", store.attempts, tc.attempts)
			}
			for id, want := range map[string]string{"old": tc.status, "new": contracts.TaskStatusWorking} {
				record, err := store.Get(t.Context(), id, "srv")
				if err != nil || record == nil || record.Status != want {
					t.Errorf("task %s = %+v, %v; want %s", id, record, err, want)
				}
			}
		})
	}
}
