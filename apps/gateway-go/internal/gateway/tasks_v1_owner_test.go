package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/mcpmeta"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/gateway/internal/taskstore"
	"github.com/mcp-platform/gateway/internal/tasktoken"
	"github.com/mcp-platform/mcptasks"
)

func v1OwnedTask(id string) map[string]any {
	return map[string]any{"taskId": id, "status": "working", "createdAt": "2026-10-28T00:00:00Z", "lastUpdatedAt": "2026-10-28T00:00:00Z", "ttl": nil}
}

func newV1OwnershipHarness(t *testing.T) (*Handler, *taskstore.Memory) {
	t.Helper()
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rpc struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&rpc); err != nil {
			t.Error(err)
			return
		}
		var result any
		switch rpc.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": mcptasks.ProtocolVersionV1, "serverInfo": map[string]any{"name": "shared-session-peer", "version": "1"}, "capabilities": map[string]any{"tools": map[string]any{}, "tasks": map[string]any{"list": map[string]any{}, "requests": map[string]any{"tools": map[string]any{"call": map[string]any{}}}}}}
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
			return
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{"name": "create", "inputSchema": map[string]any{"type": "object"}, "execution": map[string]any{"taskSupport": "optional"}}}}
		case "resources/list":
			result = map[string]any{"resources": []any{}}
		case "resources/templates/list":
			result = map[string]any{"resourceTemplates": []any{}}
		case "prompts/list":
			result = map[string]any{"prompts": []any{}}
		case "tools/call":
			meta, _ := rpc.Params["_meta"].(map[string]any)
			user, _ := meta[mcpmeta.UserContextKey].(map[string]any)
			result = map[string]any{"task": v1OwnedTask(user["subject"].(string) + "-task")}
		case mcptasks.MethodListV1:
			result = map[string]any{"tasks": []any{v1OwnedTask("alice-task"), v1OwnedTask("bob-task"), v1OwnedTask("unknown-task")}}
		default:
			result = map[string]any{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}))
	t.Cleanup(peer.Close)
	reg := registry.New()
	t.Cleanup(reg.CloseAll)
	if err := reg.Reload(t.Context(), "srv", registry.RouteConfig{URL: peer.URL, Transport: "http", Enabled: true, Expose: true}); err != nil {
		t.Fatal(err)
	}
	store := taskstore.NewMemory()
	return New(reg, mustAuditWriter(t), allAccess, WithTasks(TaskOptions{Tokens: tasktoken.New([]string{"key"}), Store: store})), store
}

func serveV1Owner(t *testing.T, h *Handler, user *contracts.UserContext, method string, params map[string]any) map[string]any {
	t.Helper()
	response := serveV1OwnerEnvelope(t, h, user, method, params)
	if response["error"] != nil {
		t.Fatalf("RPC failure: %+v", response)
	}
	return response["result"].(map[string]any)
}

func serveV1OwnerEnvelope(t *testing.T, h *Handler, user *contracts.UserContext, method string, params map[string]any) map[string]any {
	t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/mcp/srv", strings.NewReader(string(body)))
	req.Header.Set("Mcp-Protocol-Version", mcptasks.ProtocolVersionV1)
	w := httptest.NewRecorder()
	h.ServeMCP(w, req, user, "ownership", "srv")
	var response map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("response=%s: %v", w.Body.String(), err)
	}
	return response
}

func TestV1TaskListCannotClaimOtherUsersOrUnknownTasks(t *testing.T) {
	h, store := newV1OwnershipHarness(t)
	alice, bob := testUser(), testUser()
	bob.Subject = "bob"
	for _, user := range []*contracts.UserContext{alice, bob} {
		serveV1Owner(t, h, user, "tools/call", map[string]any{"name": "create", "task": map[string]any{}})
	}
	before, err := store.CountActiveByServer(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	listed := serveV1Owner(t, h, bob, mcptasks.MethodListV1, map[string]any{})["tasks"].([]any)
	if len(listed) != 1 {
		t.Fatalf("shared session list exposed %d tasks, want only Bob's already owned task", len(listed))
	}
	route, err := h.tasks.Tokens.Decode(listed[0].(map[string]any)["taskId"].(string), bob)
	if err != nil || route.DownstreamTaskID != "bob-task" {
		t.Fatalf("listed route=%+v err=%v", route, err)
	}
	after, err := store.CountActiveByServer(t.Context())
	if err != nil || before["srv"] != after["srv"] {
		t.Fatalf("listing manufactured new ownership rows: %v -> %v (%v)", before, after, err)
	}
}

func TestV1TaskListKeepsPublicationScopeAndOriginalExpiry(t *testing.T) {
	h, store := newV1OwnershipHarness(t)
	user := testUser()
	task := contracts.ParseCreateTaskResultV1(map[string]any{"task": v1OwnedTask("owned")})
	endpoint := taskListEndpoint{server: registry.ServerSnapshot{ID: "srv"}, podID: "pod-a"}
	h.publication = &publicationRoute{id: "first"}
	if _, problem := h.issueTask(&endpoint.server, task, endpoint.podID, true, user); problem != "" {
		t.Fatal(problem)
	}
	key := h.taskRecordKey(&endpoint.server, task, endpoint.podID, user)
	record, err := store.Get(t.Context(), key, "srv")
	if err != nil || record == nil {
		t.Fatalf("record=%+v err=%v", record, err)
	}
	expires := time.Now().Add(time.Minute).UTC().Truncate(time.Millisecond)
	record.ExpiresAt = expires.Format(time.RFC3339Nano)
	if err := store.Set(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"", "second", "first"} {
		if scope == "" {
			h.publication = nil
		} else {
			h.publication = &publicationRoute{id: scope}
		}
		item, err := h.ownedTaskListItem(t.Context(), endpoint, task, user)
		if err != nil {
			t.Fatal(err)
		}
		if scope != "first" {
			if item != nil {
				t.Fatalf("task listed outside its original publication: %q", scope)
			}
			continue
		}
		if item == nil {
			t.Fatal("original publication lost owned task")
		}
		route, err := h.tasks.Tokens.Decode(item["taskId"].(string), user)
		if err != nil || route.AuthorizationID != "publication:first" || route.RecordID != key || route.ExpiresAt == nil || *route.ExpiresAt != expires.UnixMilli() {
			t.Fatalf("listing rebound or extended task: %+v %v", route, err)
		}
	}
	after, err := store.Get(t.Context(), key, "srv")
	if err != nil || after == nil || after.ExpiresAt != record.ExpiresAt || after.UpdatedAt != record.UpdatedAt {
		t.Fatal("listing changed the ownership record")
	}
	h.publication = nil
	if _, problem := h.issueTask(&endpoint.server, task, endpoint.podID, true, user); problem != "" {
		t.Fatal(problem)
	}
	if key == h.taskRecordKey(&endpoint.server, task, endpoint.podID, user) {
		t.Fatal("source and publication ownership keys overlap")
	}
	// A different replica cannot reuse the existing record, even in the same publication.
	h.publication = &publicationRoute{id: "first"}
	endpoint.podID = "pod-b"
	if item, err := h.ownedTaskListItem(t.Context(), endpoint, task, user); err != nil || item != nil {
		t.Fatalf("task crossed replicas: %+v, %v", item, err)
	}
}

type failingTaskOwnership struct{ taskstore.Store }

func (s failingTaskOwnership) Get(context.Context, string, string) (*contracts.TaskRecord, error) {
	return nil, errors.New("ownership store unavailable")
}

func TestV1TaskListFailsClosedWithoutOwnership(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "no store", true: "store failure"}[fail], func(t *testing.T) {
			h, store := newV1OwnershipHarness(t)
			serveV1Owner(t, h, testUser(), "tools/call", map[string]any{"name": "create", "task": map[string]any{}})
			h.tasks.Store = nil
			if fail {
				h.tasks.Store = failingTaskOwnership{Store: store}
			}
			response := serveV1OwnerEnvelope(t, h, testUser(), mcptasks.MethodListV1, map[string]any{})
			if fail {
				problem, ok := response["error"].(map[string]any)
				if !ok || problem["code"] != float64(-32603) || response["result"] != nil {
					t.Fatalf("ownership lookup failed open: %+v", response)
				}
			} else {
				result, ok := response["result"].(map[string]any)
				if !ok || len(result["tasks"].([]any)) != 0 {
					t.Fatalf("missing ownership store exposed tasks: %+v", response)
				}
			}
		})
	}
}
