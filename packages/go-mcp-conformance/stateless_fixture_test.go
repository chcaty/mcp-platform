package mcpconformance

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

//go:embed testdata/upstream-stateless-fixtures.json
var upstreamStatelessFixtures []byte

func TestStatelessFixtureMatchesPinnedUpstream(t *testing.T) {
	var fixtures struct {
		Commit            string
		Capabilities      map[string]any
		SupportedVersions []string
		Cases             []struct {
			Name    string
			Request struct {
				Headers map[string]string
				Body    struct {
					ID     any
					Method string
					Params map[string]any
				}
			}
			Expected statelessFixtureValidation
		}
	}
	if err := json.Unmarshal(upstreamStatelessFixtures, &fixtures); err != nil {
		t.Fatal(err)
	}
	if fixtures.Commit != "c37eec888e1c6ff140af79987a40008548b7cc5f" || len(fixtures.Cases) < 20 {
		t.Fatal("missing independent upstream fixture coverage")
	}
	for _, test := range fixtures.Cases {
		t.Run(test.Name, func(t *testing.T) {
			rpc := test.Request.Body
			got := validateStatelessFixtureRequest(test.Request.Headers["mcp-protocol-version"], rpc.ID, rpc.Method, rpc.Params, fixtures.Capabilities, fixtures.SupportedVersions)
			actual, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			want, err := json.Marshal(test.Expected)
			if err != nil {
				t.Fatal(err)
			}
			if string(actual) != string(want) {
				t.Fatalf("Go = %s\nupstream = %s", actual, want)
			}
		})
	}
}

func TestAuthenticatedStatelessFixtureRejectsInitialize(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	request.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	params := map[string]any{"_meta": map[string]any{"io.modelcontextprotocol/protocolVersion": "2026-07-28", "io.modelcontextprotocol/clientCapabilities": map[string]any{}}}
	writer := httptest.NewRecorder()
	if !serveAuthFixturePreamble(writer, request, "2026-07-28", 1, "initialize", params) || writer.Code != http.StatusNotFound {
		t.Fatalf("stateless auth fixture accepted legacy initialize: %d %s", writer.Code, writer.Body.String())
	}
	var envelope struct{ Error struct{ Code int } }
	if err := json.Unmarshal(writer.Body.Bytes(), &envelope); err != nil || envelope.Error.Code != -32601 {
		t.Fatalf("incorrect method rejection: %s, %v", writer.Body.String(), err)
	}
}

func TestFixtureRequiredFieldsPreserveExplicitValues(t *testing.T) {
	input := map[string]any{"resultType": "input_required", "ttlMs": 10, "cacheScope": "public"}
	got := withRequiredFixtureResultFields("tools/list", input)
	if got["resultType"] != "input_required" || got["ttlMs"] != 10 || got["cacheScope"] != "public" {
		t.Fatalf("explicit values replaced: %+v", got)
	}
	got["cacheScope"] = "private"
	if input["cacheScope"] != "public" {
		t.Fatal("result stamping modified handler output")
	}
	if call := withRequiredFixtureResultFields("tools/call", map[string]any{}); call["resultType"] != "complete" || call["ttlMs"] != nil || call["cacheScope"] != nil {
		t.Fatalf("non-cacheable result was given cache hints: %+v", call)
	}
}
