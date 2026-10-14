package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/audit"
	"github.com/mcp-platform/gateway/internal/registry"
)

// --- audit -----------------------------------------------------------------

func TestServeMCPWritesAuditEvents(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	reg := registry.New()
	t.Cleanup(reg.CloseAll)
	if err := reg.Reload(context.Background(), "srv-1", registry.RouteConfig{
		URL: downstream.srv.URL, Transport: "http", Expose: true, Enabled: true,
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	path := filepath.Join(t.TempDir(), "audit.jsonl")
	writer, err := audit.NewWriter(path)
	if err != nil {
		t.Fatalf("audit writer: %v", err)
	}
	h := New(reg, writer, allAccess)

	doServe(t, h, "tools/call",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, testUser(), "req-ok", "srv-1")
	doServe(t, h, "tools/call",
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"nope"}}`, testUser(), "req-bad", "srv-1")
	doServe(t, h, "tools/list",
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`, testUser(), "req-list", "srv-1")
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 3 {
		t.Fatalf("audit lines = %d, want 3:\n%s", len(lines), data)
	}

	var events []contracts.AuditEvent
	for _, line := range lines {
		var ev contracts.AuditEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("audit line not JSON: %v\n%s", err, line)
		}
		events = append(events, ev)
	}
	if events[0].Action != "tool.call" || !events[0].Allowed || events[0].RequestID != "req-ok" ||
		events[0].Target != "echo" || events[0].DurationMs == nil {
		t.Fatalf("event 0 = %+v", events[0])
	}
	if events[1].Action != "tool.call" || events[1].Allowed || events[1].Error != "unknown tool" {
		t.Fatalf("event 1 = %+v", events[1])
	}
	if events[2].Action != "tool.list" || !events[2].Allowed {
		t.Fatalf("event 2 = %+v", events[2])
	}
	if events[0].Timestamp == "" {
		t.Fatal("audit timestamp not filled in")
	}
}

// --- helpers ---------------------------------------------------------------

func mustAuditWriter(t *testing.T) *audit.Writer {
	t.Helper()
	w, err := audit.NewWriter("")
	if err != nil {
		t.Fatalf("audit writer: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w
}

// --- call authorization (regression) ---------------------------------------

// discoverOnly grants discovery but not execution, which is exactly the
// boundary resources/read and prompts/get used to skip.
func discoverOnly() []contracts.AccessGrant {
	return []contracts.AccessGrant{{
		SubjectType: "authenticated",
		SubjectID:   "*",
		ServerID:    "*",
		Actions:     []string{"discover"},
	}}
}

// TestServeMCPReadPathsRequireCallGrant pins the resource-level authorization
// bypass: handleResourcesRead and handlePromptsGet forwarded to the downstream
// server without ever checking the `call` grant, so a caller holding only
// `discover` could read any resource and fetch any prompt. Node enforces `call`
// on every forwarding path through one `forward()` helper.
func TestServeMCPReadPathsRequireCallGrant(t *testing.T) {
	t.Parallel()
	for _, testCase := range []struct {
		name string
		body string
	}{
		{
			name: "resources/read",
			body: `{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"res://doc"}}`,
		},
		{
			name: "prompts/get",
			body: `{"jsonrpc":"2.0","id":1,"method":"prompts/get","params":{"name":"greet"}}`,
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			downstream := newFakeDownstream(t)
			h, _ := newHarness(t, downstream, discoverOnly)

			code, env := doServe(t, h, "", testCase.body, testUser(), "r", "srv-1")
			if code != http.StatusOK {
				t.Fatalf("status = %d", code)
			}
			errObj, ok := env["error"].(map[string]any)
			if !ok {
				t.Fatalf("a discover-only caller must be refused, got %#v", env)
			}
			if int(errObj["code"].(float64)) != -32602 {
				t.Fatalf("error code = %#v", errObj)
			}
			if msg, _ := errObj["message"].(string); !strings.Contains(msg, "Not authorized to call srv-1") {
				t.Fatalf("error message = %q", msg)
			}
			// The request must not have reached the downstream server at all.
			for _, call := range downstream.seen("resources/read") {
				t.Fatalf("resources/read reached the downstream: %+v", call)
			}
			for _, call := range downstream.seen("prompts/get") {
				t.Fatalf("prompts/get reached the downstream: %+v", call)
			}
		})
	}

	// The discovery listing itself stays available: refusing it would hide the
	// server entirely rather than deny execution.
	downstream := newFakeDownstream(t)
	h, _ := newHarness(t, downstream, discoverOnly)
	_, env := doServe(t, h, "", `{"jsonrpc":"2.0","id":1,"method":"resources/list"}`, testUser(), "r", "srv-1")
	if env["error"] != nil {
		t.Fatalf("resources/list must stay authorized: %#v", env)
	}
}

// TestServeMCPToolsCallStillRequiresCallGrant is the control for the test above:
// the tools/call path already enforced this, and it must keep doing so.
func TestServeMCPToolsCallStillRequiresCallGrant(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	h, _ := newHarness(t, downstream, discoverOnly)

	_, env := doServe(t, h, "", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, testUser(), "r", "srv-1")
	errObj, ok := env["error"].(map[string]any)
	if !ok || int(errObj["code"].(float64)) != -32602 {
		t.Fatalf("tools/call error = %#v", env)
	}
}

// TestServeMCPReadPathsAreAudited pins that the two paths record their decision
// like every other forwarding path does.
func TestServeMCPReadPathsAreAudited(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	downstream := newFakeDownstream(t)
	reg := registry.New()
	t.Cleanup(reg.CloseAll)
	if err := reg.Reload(context.Background(), "srv-1", registry.RouteConfig{
		URL: downstream.srv.URL, Transport: "http", Expose: true, Enabled: true,
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	writer, err := audit.NewWriter(path)
	if err != nil {
		t.Fatalf("audit writer: %v", err)
	}
	h := New(reg, writer, allAccess)

	doServe(t, h, "", `{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"res://doc"}}`, testUser(), "r1", "srv-1")
	doServe(t, h, "", `{"jsonrpc":"2.0","id":2,"method":"prompts/get","params":{"name":"greet"}}`, testUser(), "r2", "srv-1")
	if err := writer.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	text := string(data)
	for _, want := range []string{
		`"action":"resource.read"`, `"action":"prompt.get"`, `"allowed":true`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("audit log missing %s:\n%s", want, text)
		}
	}
}
