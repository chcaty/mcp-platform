package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/audit"
)

func TestForwardedCallsAuditTheResolvedServer(t *testing.T) {
	peer := newFakeDownstream(t)
	h, _ := newHarness(t, peer, allAccess)
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	writer, err := audit.NewWriter(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writer.Close() })
	h.audit = writer
	type expectedEvent struct {
		action, target string
		allowed        bool
	}
	var expected []expectedEvent
	requests := []struct{ method, action, params, target string }{
		{method: "tools/call", action: "tool.call", params: `{"name":"echo"}`, target: "echo"},
		{method: "resources/read", action: "resource.read", params: `{"uri":"res://doc"}`, target: "res://doc"},
		{method: "prompts/get", action: "prompt.get", params: `{"name":"greet"}`, target: "greet"},
	}
	for _, allowed := range []bool{true, false} {
		if !allowed {
			h.grants = discoverOnly
		}
		for _, endpoint := range []string{"", "srv-1"} {
			for _, request := range requests {
				body := `{"jsonrpc":"2.0","id":1,"method":"` + request.method + `","params":` + request.params + `}`
				_, response := doServe(t, h, request.method, body, testUser(), "audit-server", endpoint)
				if (response["error"] == nil) != allowed {
					t.Fatalf("unexpected %s result: %v", request.method, response)
				}
				expected = append(expected, expectedEvent{request.action, request.target, allowed})
			}
		}
	}
	h.grants = allAccess
	peer.killConnections()
	for _, request := range requests {
		body := `{"jsonrpc":"2.0","id":2,"method":"` + request.method + `","params":` + request.params + `}`
		_, response := doServe(t, h, request.method, body, testUser(), "audit-downstream-error", "")
		if response["error"] == nil {
			t.Fatalf("fixture did not fail %s", request.method)
		}
		expected = append(expected, expectedEvent{request.action, request.target, false})
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != len(expected) {
		t.Fatalf("audit events=%d, want %d: %s", len(lines), len(expected), data)
	}
	for index, line := range lines {
		var event contracts.AuditEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		want := expected[index]
		if event.ServerID != "srv-1" || event.Action != want.action || event.Target != want.target || event.Allowed != want.allowed {
			t.Errorf("event %d lost its resolved server/decision: %+v", index, event)
		}
	}
}

func TestPublicationCallsAuditThePublicationID(t *testing.T) {
	peer := newFakeDownstream(t)
	h, reg := newHarness(t, peer, allAccess)
	source := reg.Get("srv-1").Tools[0].Descriptor
	descriptor := map[string]any{}
	for key, value := range source {
		descriptor[key] = value
	}
	descriptor["name"] = "alias"
	sum := sha256.Sum256([]byte(contracts.CanonicalJSON(source)))
	publication := contracts.RouteToolPublication{Revision: 1, Tools: []contracts.ToolPublicationBinding{{
		ExposedName: "alias", SourceServerID: "srv-1", SourceToolName: "echo", Descriptor: descriptor, DescriptorSHA256: hex.EncodeToString(sum[:]),
	}}}
	path := filepath.Join(t.TempDir(), "publication-audit.jsonl")
	writer, err := audit.NewWriter(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writer.Close() })
	h.audit = writer
	if response := serveTestPublication(t, h, publication, "selected", "tools/call", `{"name":"alias"}`, false); response["error"] != nil {
		t.Fatal(response)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var event contracts.AuditEvent
	if err := json.Unmarshal(data, &event); err != nil {
		t.Fatal(err)
	}
	if event.ServerID != "selected" || event.Target != "alias" || !event.Allowed {
		t.Fatalf("publication identity lost: %+v", event)
	}
}
