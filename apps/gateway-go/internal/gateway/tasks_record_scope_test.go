package gateway

import (
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/gateway/internal/taskstore"
	"github.com/mcp-platform/gateway/internal/tasktoken"
)

func TestTaskBookkeepingScopesRepeatedIDs(t *testing.T) {
	t.Parallel()
	codec := tasktoken.New([]string{"key"})
	state := taskstore.NewMemory()
	h := &Handler{tasks: TaskOptions{Tokens: codec, Store: state}}
	task := contracts.ParseCreateTaskResult(map[string]any{"resultType": "task", "taskId": "local-id", "status": "working", "createdAt": "2026-10-10T00:00:00Z", "lastUpdatedAt": "2026-10-10T00:00:00Z", "ttlMs": nil})
	if task == nil {
		t.Fatal("invalid task fixture")
	}
	first := testUser()
	second := *first
	second.Subject = "another-user"
	routes := make([]*tasktoken.Route, 0, 3)
	for _, entry := range []struct {
		pod  string
		user *contracts.UserContext
	}{{"p0", first}, {"p1", first}, {"p0", &second}, {"p0", first}} {
		result, problem := h.issueTask(&registry.ServerSnapshot{ID: "srv"}, task, entry.pod, true, entry.user)
		if problem != "" {
			t.Fatal(problem)
		}
		route, err := codec.Decode(result["taskId"].(string), entry.user)
		if err != nil {
			t.Fatal(err)
		}
		if route.DownstreamTaskID != "local-id" || route.PodID != entry.pod || route.RecordID == "" {
			t.Fatalf("route=%+v", route)
		}
		routes = append(routes, route)
	}
	counts, err := state.CountActiveByServer(t.Context())
	if err != nil || counts["srv"] != 3 {
		t.Fatalf("colliding task records: counts=%v err=%v", counts, err)
	}
	if routes[0].RecordKey() != routes[3].RecordKey() {
		t.Fatal("relisting the same task duplicated its record")
	}
	if err := state.UpdateStatus(t.Context(), routes[0].RecordKey(), "srv", taskstore.Update{Status: contracts.TaskStatusCancelled}); err != nil {
		t.Fatal(err)
	}
	for _, route := range routes[1:3] {
		record, err := state.Get(t.Context(), route.RecordKey(), "srv")
		if err != nil || record == nil || record.Status != contracts.TaskStatusWorking {
			t.Fatalf("cancelling one task changed another: %+v %v", record, err)
		}
	}
	legacy := tasktoken.Route{DownstreamTaskID: "legacy-id"}
	if legacy.RecordKey() != "legacy-id" {
		t.Fatal("legacy token storage lookup changed")
	}
}

func TestTaskBookkeepingScopesRuntimeReplacements(t *testing.T) {
	codec, store := tasktoken.New([]string{"key"}), taskstore.NewMemory()
	h := &Handler{tasks: TaskOptions{Tokens: codec, Store: store}}
	task := contracts.ParseCreateTaskResult(map[string]any{"resultType": "task", "taskId": "local-id", "status": "working", "createdAt": "2026-10-10T00:00:00Z", "lastUpdatedAt": "2026-10-10T00:00:00Z", "ttlMs": nil})
	var previous *tasktoken.Route
	for _, revision := range []string{"first", "replacement"} {
		entry := registry.ServerSnapshot{ID: "srv", Config: registry.RouteConfig{URL: "http://runtime/mcp", Transport: "http", CapabilityRevision: revision}}
		result, problem := h.issueTask(&entry, task, "", true, testUser())
		if problem != "" {
			t.Fatal(problem)
		}
		route, err := codec.Decode(result["taskId"].(string), testUser())
		if err != nil {
			t.Fatal(err)
		}
		if route.TargetID == "" {
			t.Fatal("issued task has no stable runtime target")
		}
		if previous != nil && (previous.TargetID == route.TargetID || previous.RecordKey() == route.RecordKey()) {
			t.Fatal("replacement reused another runtime's task identity or terminal cache key")
		}
		previous = route
	}
	counts, err := store.CountActiveByServer(t.Context())
	if err != nil || counts["srv"] != 2 {
		t.Fatalf("same local ID/creation time collided across runtimes: %v, %v", counts, err)
	}
}
