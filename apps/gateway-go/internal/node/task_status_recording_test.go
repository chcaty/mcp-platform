package node

import (
	"context"
	"fmt"

	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/routetarget"
	"github.com/mcp-platform/gateway/internal/taskstore"
	"github.com/mcp-platform/gateway/internal/tasktoken"
)

// recordingTaskStore is a shared-capable store that records the transitions the
// node writes and the load reads it performs, so a test can assert both the
// recorded outcome and the refresh without a database.
type recordingTaskStore struct {
	mu        sync.Mutex
	record    *contracts.TaskRecord
	updates   []taskstore.Update
	loadReads int
}

func (s *recordingTaskStore) Set(context.Context, *contracts.TaskRecord) error { return nil }

func (s *recordingTaskStore) Get(context.Context, string, string) (*contracts.TaskRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.record == nil {
		return nil, nil
	}
	copied := *s.record
	return &copied, nil
}

func (s *recordingTaskStore) UpdateStatus(_ context.Context, _, _ string, update taskstore.Update) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updates = append(s.updates, update)
	// Apply the write like the real stores do, so a later read sees what the node
	// recorded (the tasks/get assertions below depend on it).
	if s.record != nil {
		s.record.Status = update.Status
		if update.Result != nil {
			s.record.Result = update.Result
		}
		if update.Error != "" {
			s.record.Error = update.Error
		}
		s.record.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	return nil
}

func (s *recordingTaskStore) CountActiveByServer(context.Context) (map[string]int, error) {
	return map[string]int{}, nil
}

func (s *recordingTaskStore) CountActiveByPod(context.Context) (map[routetarget.Replica]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadReads++
	return map[routetarget.Replica]int{}, nil
}

func (s *recordingTaskStore) FailTasksOnPods(context.Context, string, []string, time.Time, string) (int, error) {
	return 0, nil
}

func (s *recordingTaskStore) FailTasksForServer(context.Context, string, string) (int, error) {
	return 0, nil
}

func (s *recordingTaskStore) Cleanup(context.Context) (int, error) { return 0, nil }
func (s *recordingTaskStore) Close() error                         { return nil }
func (s *recordingTaskStore) Shared() bool                         { return true }

func (s *recordingTaskStore) recordedUpdates() []taskstore.Update {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]taskstore.Update(nil), s.updates...)
}

func (s *recordingTaskStore) loadReadCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadReads
}

// taskStatusNode wires a node whose task store is the recording stub, with one
// working task already recorded for the route the token carries.
func taskStatusNode(t *testing.T, user *contracts.UserContext) (*Node, *fakeDownstream, *recordingTaskStore) {
	t.Helper()
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	registerServerWithGrants(t, n, "srv-1", downstream, allAccess())
	now := time.Now().UTC()
	n.tasks = &recordingTaskStore{record: &contracts.TaskRecord{
		TaskID:         "down-1",
		SourceServerID: "srv-1",
		OwnerHash:      tasktoken.OwnerHash(user),
		Status:         contracts.TaskStatusWorking,
		CreatedAt:      now.Format(time.RFC3339Nano),
		UpdatedAt:      now.Format(time.RFC3339Nano),
		ExpiresAt:      now.Add(time.Hour).Format(time.RFC3339Nano),
	}}
	return n, downstream, n.tasks.(*recordingTaskStore)
}

// Acknowledgement means cancellation intent was received, not that work ended.
func TestTasksCancelAckDoesNotChangeObservedStatus(t *testing.T) {
	t.Parallel()
	user := testUser()
	n, downstream, recorder := taskStatusNode(t, user)
	downstream.setTaskResult(func(string, map[string]any) map[string]any {
		return map[string]any{"resultType": "complete", "status": contracts.TaskStatusCancelled}
	})
	token := mintTaskToken(t, n, defaultRoute(), user)
	before := *recorder.record
	response := runTask(t, n, "tasks/cancel", fmt.Sprintf(`{"taskId":%q}`, token), user, "cancel")
	if rpcResult(t, response)["resultType"] != "complete" {
		t.Fatalf("cancel result = %+v", response)
	}
	if updates := recorder.recordedUpdates(); len(updates) != 0 {
		t.Fatalf("ACK invented a task transition: %+v", updates)
	}
	if recorder.record.Status != before.Status || recorder.record.UpdatedAt != before.UpdatedAt || recorder.loadReadCount() != 0 {
		t.Fatal("ACK changed observed state or active-load accounting")
	}
}

func TestTasksCancelAckKeepsWorkingUntilAuthoritativeCompletion(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	registerServerWithGrants(t, n, "srv-1", downstream, allAccess())
	user := testUser()
	seedTaskRecord(t, n, "down-1", "srv-1", "", contracts.TaskStatusWorking, user, nil)
	downstream.setTaskResult(func(method string, _ map[string]any) map[string]any {
		if method == "tasks/cancel" {
			return map[string]any{"resultType": "complete"}
		}
		return map[string]any{"taskId": "down-1", "status": contracts.TaskStatusWorking}
	})
	token := mintTaskToken(t, n, defaultRoute(), user)
	rpcResult(t, runTask(t, n, "tasks/cancel", fmt.Sprintf(`{"taskId":%q}`, token), user, "cancel"))
	counts, err := n.tasks.CountActiveByServer(t.Context())
	if err != nil || counts["srv-1"] != 1 {
		t.Fatalf("ACK released active work: %v, %v", counts, err)
	}
	working := rpcResult(t, runTask(t, n, "tasks/get", fmt.Sprintf(`{"taskId":%q}`, token), user, "working"))
	if working["status"] != contracts.TaskStatusWorking || len(downstream.seenMethod("tasks/get")) != 1 {
		t.Fatalf("get after ACK did not observe downstream: %+v", working)
	}
	downstream.setTaskResult(func(string, map[string]any) map[string]any {
		return map[string]any{"taskId": "down-1", "status": contracts.TaskStatusCompleted, "value": 42}
	})
	completed := rpcResult(t, runTask(t, n, "tasks/get", fmt.Sprintf(`{"taskId":%q}`, token), user, "complete"))
	if completed["status"] != contracts.TaskStatusCompleted {
		t.Fatalf("task could not finish after cancellation intent: %+v", completed)
	}
	counts, err = n.tasks.CountActiveByServer(t.Context())
	if err != nil || counts["srv-1"] != 0 {
		t.Fatalf("completion did not release active work: %v, %v", counts, err)
	}
	before := len(downstream.seenMethod("tasks/get"))
	rpcResult(t, runTask(t, n, "tasks/get", fmt.Sprintf(`{"taskId":%q}`, token), user, "cached"))
	if len(downstream.seenMethod("tasks/get")) != before {
		t.Fatal("authoritative terminal snapshot was not cached")
	}
}

// A downstream status the extension does not define must not be written into the
// shared table: it is the row every reader interprets, and any non-"working"
// string used to be accepted.
func TestTasksTerminalStatusMustBeInTheVocabulary(t *testing.T) {
	t.Parallel()
	for _, testCase := range []struct {
		name       string
		downstream string
		wantStatus string
		wantWrite  bool
	}{
		{name: "extension status is stored", downstream: "completed", wantStatus: contracts.TaskStatusCompleted, wantWrite: true},
		{name: "legacy spelling is normalized", downstream: contracts.TaskStatusLegacyCanceled, wantStatus: contracts.TaskStatusCancelled, wantWrite: true},
		{name: "undefined status is refused", downstream: "banana", wantWrite: false},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			user := testUser()
			n, downstream, recorder := taskStatusNode(t, user)
			downstream.setTaskResult(func(string, map[string]any) map[string]any {
				return map[string]any{"taskId": "down-1", "status": testCase.downstream, "value": 7}
			})

			token := mintTaskToken(t, n, defaultRoute(), user)
			resp := runTask(t, n, "tasks/update", fmt.Sprintf(`{"taskId":%q,"inputResponses":{}}`, token), user, "req-1")
			if got := rpcResult(t, resp)["status"]; got != contracts.NormalizeTaskStatus(testCase.downstream) {
				t.Fatalf("forwarded status = %v, want canonical spelling", got)
			}

			updates := recorder.recordedUpdates()
			if !testCase.wantWrite {
				if len(updates) != 0 {
					t.Fatalf("an undefined status must not be stored: %#v", updates)
				}
				if recorder.loadReadCount() != 0 {
					t.Error("nothing changed, so the load view must not be refreshed")
				}
				return
			}
			if len(updates) != 1 || updates[0].Status != testCase.wantStatus {
				t.Fatalf("recorded updates = %#v, want status %q", updates, testCase.wantStatus)
			}
			if recorder.loadReadCount() == 0 {
				t.Fatal("a terminal transition must refresh the per-replica load view")
			}
		})
	}
}
