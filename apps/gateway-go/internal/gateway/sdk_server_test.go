package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestModernRawProxyResultsHaveDiscriminator(t *testing.T) {
	h, _ := newHarness(t, newFakeDownstream(t), allAccess)
	for _, method := range []string{"tools/list", "resources/list", "prompts/list", "tools/call"} {
		t.Run(method, func(t *testing.T) {
			params := map[string]any{"_meta": map[string]any{
				"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
				"io.modelcontextprotocol/clientCapabilities": map[string]any{},
				"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "test", "version": "1"},
			}}
			if method == "tools/call" {
				params["name"] = platformCurrentUserToolName
			}
			body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
			r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(string(body)))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json, text/event-stream")
			r.Header.Set("Mcp-Protocol-Version", "2026-07-28")
			r.Header.Set("Mcp-Method", method)
			if method == "tools/call" {
				r.Header.Set("Mcp-Name", platformCurrentUserToolName)
			}
			w := httptest.NewRecorder()
			h.ServeMCP(w, r, testUser(), "modern-result", "")
			if w.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			var response struct {
				Result map[string]any `json:"result"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Result["resultType"] != "complete" {
				t.Fatalf("response=%s err=%v", w.Body.String(), err)
			}
		})
	}
}

func TestOfficialSDKClientInteroperability(t *testing.T) {
	for _, version := range []string{"2025-03-26", "2025-11-25", "2026-07-28"} {
		t.Run(version, func(t *testing.T) {
			h, _ := newHarness(t, newFakeDownstream(t), func() []contracts.AccessGrant { return nil })
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				h.ServeMCP(w, r, testUser(), "sdk-request", "")
			}))
			t.Cleanup(server.Close)
			client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
			session, err := client.Connect(
				t.Context(),
				&mcp.StreamableClientTransport{Endpoint: server.URL, DisableStandaloneSSE: true},
				&mcp.ClientSessionOptions{ProtocolVersion: version},
			)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = session.Close() })
			result, err := session.ListTools(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Tools) != 1 || result.Tools[0].Name != platformCurrentUserToolName {
				t.Fatalf("tools=%+v", result.Tools)
			}
			called, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: platformCurrentUserToolName})
			if err != nil {
				t.Fatal(err)
			}
			if called.IsError || len(called.Content) != 1 {
				t.Fatalf("current user result=%+v", called)
			}
			// Ping belongs to the legacy protocol; the sessionless protocol removes it.
			if version < "2026-07-28" {
				if err := session.Ping(t.Context(), &mcp.PingParams{}); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestSDKRejectsMismatchedModernHeaders(t *testing.T) {
	h, _ := newHarness(t, newFakeDownstream(t), func() []contracts.AccessGrant { return nil })
	for _, test := range []struct {
		name         string
		methodHeader string
		wantStatus   int
	}{
		{name: "matching", methodHeader: "tools/list", wantStatus: http.StatusOK},
		{name: "mismatched", methodHeader: "tools/call", wantStatus: http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":"original","method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"test","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}}`))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json, text/event-stream")
			r.Header.Set("Mcp-Protocol-Version", "2026-07-28")
			r.Header.Set("Mcp-Method", test.methodHeader)
			w := httptest.NewRecorder()
			h.ServeMCP(w, r, testUser(), "request", "")
			if w.Code != test.wantStatus {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
		})
	}
}
