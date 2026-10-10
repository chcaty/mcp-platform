package node

import (
	"context"
	"fmt"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/routing"
	"github.com/mcp-platform/gateway/internal/store"
)

// recordingTaskStore is a shared-capable store that records the transitions the
// node writes and the load reads it performs, so a test can assert both the
// recorded outcome and the refresh without a database.
type recordingTaskStore struct {
	mu        sync.Mutex
	record    *contracts.TaskRecord
	updates   []store.TaskStoreUpdate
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

func (s *recordingTaskStore) UpdateStatus(_ context.Context, _, _ string, update store.TaskStoreUpdate) error {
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

func (s *recordingTaskStore) CountActiveByPod(context.Context) (map[string]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadReads++
	return map[string]int{}, nil
}

func (s *recordingTaskStore) FailTasksOnPods(context.Context, []string, string) (int, error) {
	return 0, nil
}

func (s *recordingTaskStore) FailTasksForServer(context.Context, string, string) (int, error) {
	return 0, nil
}

func (s *recordingTaskStore) Cleanup(context.Context) (int, error) { return 0, nil }
func (s *recordingTaskStore) Close() error                         { return nil }
func (s *recordingTaskStore) Shared() bool                         { return true }

func (s *recordingTaskStore) recordedUpdates() []store.TaskStoreUpdate {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]store.TaskStoreUpdate(nil), s.updates...)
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
	n.tasks = &recordingTaskStore{record: &contracts.TaskRecord{
		TaskID:         "down-1",
		SourceServerID: "srv-1",
		OwnerHash:      routing.TaskOwnerHash(user),
		Status:         contracts.TaskStatusWorking,
		CreatedAt:      time.Now().UTC().Format(time.RFC3339Nano),
		UpdatedAt:      time.Now().UTC().Format(time.RFC3339Nano),
		ExpiresAt:      time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano),
	}}
	return n, downstream, n.tasks.(*recordingTaskStore)
}

// A cancellation is answered with the `resultType: "complete"` acknowledgement,
// which carries no status. Recording it is what stops the platform counting a
// task that already ended as active work (the HPA's active-task metric reads
// exactly the non-terminal rows).
//
// Callers without a version header retain the historical task-shaped cache.
// The ACK itself must never be cached as a get snapshot. Current V2 HTTP tests
// separately require the actual downstream snapshot and its wire fields.
func TestTasksCancelCompletionAckRecordsCancelled(t *testing.T) {
	t.Parallel()
	user := testUser()
	n, downstream, recorder := taskStatusNode(t, user)
	downstream.setTaskResult(func(method string, _ map[string]any) map[string]any {
		if method == "tasks/cancel" {
			return map[string]any{"resultType": "complete"}
		}
		return map[string]any{"taskId": "down-1", "status": contracts.TaskStatusWorking}
	})

	token := mintTaskToken(t, n, defaultRoute(), user)
	// Snapshot the fixture before the write: the stub store applies the update
	// (like the real stores, which stamp updated_at), so reading it afterwards
	// would compare against the post-update values.
	createdAt, updatedAt := recorder.record.CreatedAt, recorder.record.UpdatedAt
	resp := runTask(t, n, "tasks/cancel", fmt.Sprintf(`{"taskId":%q}`, token), user, "req-1")
	if rpcResult(t, resp)["resultType"] != "complete" {
		t.Fatalf("result = %#v, want the downstream acknowledgement", resp)
	}

	updates := recorder.recordedUpdates()
	if len(updates) != 1 {
		t.Fatalf("recorded updates = %#v, want exactly one", updates)
	}
	if updates[0].Status != contracts.TaskStatusCancelled {
		t.Fatalf("recorded status = %q, want %q", updates[0].Status, contracts.TaskStatusCancelled)
	}
	if updates[0].Result == nil {
		t.Fatal("the cancellation must record a terminal result")
	}
	stored, ok := updates[0].Result.(map[string]any)
	if !ok {
		t.Fatalf("recorded result = %#v, want a task object", updates[0].Result)
	}
	if _, ack := stored["resultType"]; ack {
		t.Error("the bare acknowledgement must not be cached as the task's terminal result")
	}
	// The members the extension's detailed-task schema requires, with the
	// record's own values (the schema's `lastUpdatedAt` is the record's
	// `updatedAt`; its `ttlMs` is the record's lifetime, ExpiresAt - CreatedAt).
	if stored["taskId"] != "down-1" {
		t.Errorf("taskId = %v, want the record's own down-1", stored["taskId"])
	}
	if stored["status"] != contracts.TaskStatusCancelled {
		t.Errorf("status = %v, want %q", stored["status"], contracts.TaskStatusCancelled)
	}
	if storedCreatedAt, _ := stored["createdAt"].(string); storedCreatedAt != createdAt {
		t.Errorf("createdAt = %q, want the record's %q", storedCreatedAt, createdAt)
	}
	if lastUpdatedAt, _ := stored["lastUpdatedAt"].(string); lastUpdatedAt != updatedAt {
		t.Errorf("lastUpdatedAt = %q, want the record's %q", lastUpdatedAt, updatedAt)
	}
	// The fixture's record expires an hour after it was created.
	ttlMs, ok := stored["ttlMs"].(int64)
	if !ok {
		t.Fatalf("ttlMs = %#v, want the record's lifetime in milliseconds", stored["ttlMs"])
	}
	if ttlMs < 3_500_000 || ttlMs > 3_600_000 {
		t.Errorf("ttlMs = %d, want ~3600000 (the record's ExpiresAt - CreatedAt)", ttlMs)
	}
	// A task that just ended frees capacity, and the replica selector weights the
	// per-replica counts this read refreshes.
	if recorder.loadReadCount() == 0 {
		t.Fatal("cancelling a task must refresh the per-replica load view")
	}
}

// Historical callers without a version header can read a task-shaped cancelled
// cache. A bare ACK has no status, timestamps or lifetime and cannot answer get.
func TestTasksCancelAckGetAnswersDetailedTask(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, nil)
	downstream := newFakeDownstream(t)
	registerServerWithGrants(t, n, "srv-1", downstream, allAccess())
	user := testUser()
	record := &contracts.TaskRecord{
		TaskID:         "down-1",
		SourceServerID: "srv-1",
		OwnerHash:      routing.TaskOwnerHash(user),
		Status:         contracts.TaskStatusWorking,
		CreatedAt:      time.Now().Add(-30 * time.Second).UTC().Format(time.RFC3339Nano),
		UpdatedAt:      time.Now().UTC().Format(time.RFC3339Nano),
		ExpiresAt:      time.Now().Add(30 * time.Minute).UTC().Format(time.RFC3339Nano),
	}
	if err := n.taskStore().Set(t.Context(), record); err != nil {
		t.Fatalf("seed task record: %v", err)
	}

	downstream.setTaskResult(func(method string, _ map[string]any) map[string]any {
		if method == "tasks/cancel" {
			return map[string]any{"resultType": "complete"}
		}
		return map[string]any{"taskId": "down-1", "status": contracts.TaskStatusWorking}
	})

	token := mintTaskToken(t, n, defaultRoute(), user)
	cancel := runTask(t, n, "tasks/cancel", fmt.Sprintf(`{"taskId":%q}`, token), user, "req-1")
	if rpcResult(t, cancel)["resultType"] != "complete" {
		t.Fatalf("cancel result = %#v, want the downstream acknowledgement", cancel)
	}

	before := len(downstream.seen())
	get := runTask(t, n, "tasks/get", fmt.Sprintf(`{"taskId":%q}`, token), user, "req-2")
	result := rpcResult(t, get)

	// Required by the detailed-task schema: taskId, status, createdAt,
	// lastUpdatedAt and ttlMs (integer or null).
	if result["taskId"] != token {
		t.Errorf("taskId = %v, want the caller's external task id %v", result["taskId"], token)
	}
	if result["status"] != contracts.TaskStatusCancelled {
		t.Errorf("status = %v, want %q", result["status"], contracts.TaskStatusCancelled)
	}
	for _, member := range []string{"createdAt", "lastUpdatedAt"} {
		timestamp, ok := result[member].(string)
		if !ok || timestamp == "" {
			t.Fatalf("%s = %#v, want an RFC3339 timestamp", member, result[member])
		}
		if _, ok := contracts.ParseTimestampMillis(timestamp); !ok {
			t.Errorf("%s = %q, want a parseable RFC3339 timestamp", member, timestamp)
		}
	}
	rawTTL, present := result["ttlMs"]
	if !present {
		t.Fatal("ttlMs is required by the detailed-task schema (integer or null)")
	}
	switch ttl := rawTTL.(type) {
	case nil:
		// null is schema-valid.
	case float64:
		if ttl < 0 || ttl != math.Trunc(ttl) {
			t.Errorf("ttlMs = %v, want a non-negative integer or null", ttl)
		}
	default:
		t.Errorf("ttlMs = %#v, want an integer or null", rawTTL)
	}
	// The stored timestamps are the record's own, not invented.
	if result["createdAt"] != record.CreatedAt {
		t.Errorf("createdAt = %v, want the record's %v", result["createdAt"], record.CreatedAt)
	}
	// A terminal task is answered from the store.
	if len(downstream.seen()) != before {
		t.Fatalf("terminal task must not hit the downstream again: %v", downstream.seen())
	}
}

// A cancellation acknowledgement for a task the store does not hold still
// records a schema-valid object instead of skipping the transition.
func TestCancelledTaskResultWithoutRecord(t *testing.T) {
	t.Parallel()
	route := routing.TaskRoute{SourceServerID: "srv-1", DownstreamTaskID: "down-1"}
	result := cancelledTaskResult(nil, route)
	if result["taskId"] != "down-1" || result["status"] != contracts.TaskStatusCancelled {
		t.Fatalf("result = %#v", result)
	}
	for _, member := range []string{"createdAt", "lastUpdatedAt"} {
		if timestamp, _ := result[member].(string); timestamp == "" {
			t.Errorf("%s = %#v, want a timestamp", member, result[member])
		}
	}
	if ttl, present := result["ttlMs"]; !present || ttl != nil {
		t.Errorf("ttlMs = %#v (present=%v), want an explicit null", ttl, present)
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
