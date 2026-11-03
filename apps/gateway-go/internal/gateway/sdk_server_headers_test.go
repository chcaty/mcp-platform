package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestModernToolHeadersMatchAuthorizedSchema(t *testing.T) {
	downstream := newFakeDownstream(t)
	downstream.setTools([]map[string]any{{"name": "echo", "inputSchema": map[string]any{
		"type": "object", "properties": map[string]any{
			"region": map[string]any{"type": "string", "x-mcp-header": "Region"},
		},
	}}})
	h, reg := newHarness(t, downstream, allAccess)
	source := reg.Get("srv-1").Tools[0].Descriptor
	descriptor := map[string]any{}
	for key, value := range source {
		descriptor[key] = value
	}
	descriptor["name"] = "alias"
	sum := sha256.Sum256([]byte(contracts.CanonicalJSON(source)))
	publication := contracts.RouteToolPublication{Revision: 1, Tools: []contracts.ToolPublicationBinding{{
		ExposedName: "alias", SourceServerID: "srv-1", SourceToolName: "echo",
		Descriptor: descriptor, DescriptorSHA256: hex.EncodeToString(sum[:]),
	}}}
	for _, endpoint := range []string{"aggregate", "server", "publication"} {
		for _, test := range []struct {
			name   string
			header string
			want   int
		}{
			{name: "matching", header: "body-region", want: http.StatusOK},
			{name: "missing", want: http.StatusBadRequest},
			{name: "mismatched", header: "header-region", want: http.StatusBadRequest},
		} {
			t.Run(endpoint+"/"+test.name, func(t *testing.T) {
				name := "echo"
				if endpoint == "publication" {
					name = "alias"
				}
				params := map[string]any{"name": name, "arguments": map[string]any{"region": "body-region"}, "_meta": map[string]any{
					"io.modelcontextprotocol/protocolVersion": "2026-07-28", "io.modelcontextprotocol/clientCapabilities": map[string]any{},
				}}
				body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": params})
				if err != nil {
					t.Fatal(err)
				}
				r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(string(body)))
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("Accept", "application/json, text/event-stream")
				r.Header.Set("Mcp-Protocol-Version", "2026-07-28")
				r.Header.Set("Mcp-Method", "tools/call")
				r.Header.Set("Mcp-Name", name)
				if test.header != "" {
					r.Header.Set("Mcp-Param-Region", test.header)
				}
				before := len(downstream.seen("tools/call"))
				w := httptest.NewRecorder()
				switch endpoint {
				case "publication":
					h.ServePublication(w, r, testUser(), "headers", "selected", publication, false)
				case "server":
					h.ServeMCP(w, r, testUser(), "headers", "srv-1")
				default:
					h.ServeMCP(w, r, testUser(), "headers", "")
				}
				if w.Code != test.want {
					t.Fatalf("HTTP %d, want %d: %s", w.Code, test.want, w.Body.String())
				}
				if test.want == http.StatusBadRequest {
					var response struct {
						Error struct{ Code int } `json:"error"`
					}
					if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Error.Code != -32020 {
						t.Fatalf("missing HeaderMismatch: %s, err=%v", w.Body.String(), err)
					}
					if len(downstream.seen("tools/call")) != before {
						t.Fatal("rejected request reached the downstream")
					}
				}
			})
		}
	}
}

func TestSDKToolSchemaRegistrationUsesVisibleRoutes(t *testing.T) {
	downstream := newFakeDownstream(t)
	h, _ := newHarness(t, downstream, allAccess)
	request := &jsonrpc.Request{Method: "tools/call", Params: json.RawMessage(`{"name":"echo"}`)}
	for _, test := range []struct {
		name, serverID string
		grants         func() []contracts.AccessGrant
		wantTools      int
	}{
		{name: "visible", grants: allAccess, wantTools: 1},
		{name: "different server", serverID: "other", grants: allAccess},
		{name: "no discover grant", grants: func() []contracts.AccessGrant { return nil }},
	} {
		t.Run(test.name, func(t *testing.T) {
			h.grants = test.grants
			server := mcp.NewServer(&mcp.Implementation{Name: "scope-check", Version: "1"}, nil)
			if err := h.registerSDKToolSchema(server, request, testUser(), test.serverID); err != nil {
				t.Fatal(err)
			}
			clientTransport, serverTransport := mcp.NewInMemoryTransports()
			serverSession, err := server.Connect(t.Context(), serverTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = serverSession.Close() })
			client := mcp.NewClient(&mcp.Implementation{Name: "scope-check", Version: "1"}, nil)
			session, err := client.Connect(t.Context(), clientTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = session.Close() })
			tools, err := session.ListTools(t.Context(), nil)
			if err != nil || len(tools.Tools) != test.wantTools {
				t.Fatalf("tools=%+v err=%v; want %d registered tools", tools, err, test.wantTools)
			}
		})
	}
}

func TestInvalidSDKToolSchemaDoesNotPanic(t *testing.T) {
	downstream := newFakeDownstream(t)
	downstream.setTools([]map[string]any{{"name": "echo", "inputSchema": map[string]any{
		"type": "object", "properties": map[string]any{
			"region": map[string]any{"type": "number", "x-mcp-header": "Region"},
		},
	}}})
	h, _ := newHarness(t, downstream, allAccess)
	server := mcp.NewServer(&mcp.Implementation{Name: "invalid-schema", Version: "1"}, nil)
	request := &jsonrpc.Request{Method: "tools/call", Params: json.RawMessage(`{"name":"echo"}`)}
	if err := h.registerSDKToolSchema(server, request, testUser(), "srv-1"); err == nil {
		t.Fatal("invalid upstream header annotation accepted")
	}
	request.Method = "tools/list"
	if err := h.registerSDKToolSchema(server, request, testUser(), "srv-1"); err != nil {
		t.Fatalf("unrelated method rejected by invalid tool: %v", err)
	}
}
