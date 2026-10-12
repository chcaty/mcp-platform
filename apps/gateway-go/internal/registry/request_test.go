package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// --- RawRequest -----------------------------------------------------------

func TestModernProtocolHeadersUseAnnotatedArgumentsOnly(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	params := map[string]any{
		"name": "lookup",
		"arguments": map[string]any{
			"secret": "keep-in-body",
			"region": "日本",
			"nested": map[string]any{"count": float64(42)},
		},
	}
	schema := map[string]any{"properties": map[string]any{
		"region": map[string]any{"type": "string", "x-mcp-header": "Region"},
		"nested": map[string]any{"type": "object", "properties": map[string]any{
			"count": map[string]any{"type": "integer", "x-mcp-header": "Count"},
		}},
	}}
	setProtocolHeaders(req, "tools/call", params, modernProtocolVersion, "", schema)
	if got := req.Header.Get("Mcp-Name"); got != "lookup" {
		t.Fatalf("tool Mcp-Name=%q", got)
	}
	if got := req.Header.Get("Mcp-Param-Region"); got != "=?base64?5pel5pys?=" {
		t.Fatalf("region header=%q", got)
	}
	if got := req.Header.Get("Mcp-Param-Count"); got != "42" {
		t.Fatalf("count header=%q", got)
	}
	if got := req.Header.Get("Mcp-Param-secret"); got != "" {
		t.Fatalf("unannotated argument leaked in header: %q", got)
	}
	read := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	setProtocolHeaders(read, "resources/read", map[string]any{"uri": "res://docs/42"}, modernProtocolVersion, "", nil)
	if got := read.Header.Get("Mcp-Name"); got != "res://docs/42" {
		t.Fatalf("resource Mcp-Name=%q", got)
	}
	legacy := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	setProtocolHeaders(legacy, "tools/call", params, legacyProtocolVersion, "", schema)
	if got := legacy.Header.Get("Mcp-Param-Region"); got != "" {
		t.Fatalf("legacy parameter header=%q", got)
	}
}

func TestRawModernToolCallUsesDiscoveredHeaderSchema(t *testing.T) {
	fake := newFakeMCP(t)
	fake.setLists([]map[string]any{{
		"name": "lookup",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
			"region": map[string]any{"type": "string", "x-mcp-header": "Region"},
			"secret": map[string]any{"type": "string"},
		}},
	}}, nil, nil)
	fake.setRPCOverride(func(method string, _ any, _ map[string]any) (any, *jsonRPCError, string) {
		if method == "server/discover" {
			return map[string]any{
				"resultType": "complete", "supportedVersions": []string{modernProtocolVersion},
				"capabilities": map[string]any{"tools": map[string]any{}},
			}, nil, ""
		}
		return nil, nil, ""
	})
	registry := New()
	t.Cleanup(registry.CloseAll)
	if err := registry.Reload(t.Context(), "modern", RouteConfig{URL: fake.srv.URL, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	_, err := registry.RawRequest(t.Context(), "modern", "", "tools/call", map[string]any{
		"name": "lookup", "arguments": map[string]any{"region": "日本", "secret": "private"},
	}, 7)
	if err != nil {
		t.Fatal(err)
	}
	calls := fake.requestsFor("tools/call")
	if len(calls) != 1 || calls[0].Headers.Get("Mcp-Name") != "lookup" ||
		calls[0].Headers.Get("Mcp-Param-Region") != "=?base64?5pel5pys?=" ||
		calls[0].Headers.Get("Mcp-Param-secret") != "" {
		t.Fatalf("modern call headers = %#v", calls)
	}
}

func TestRawRequestForwardsAndReturnsResult(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	r := New()
	if err := r.Reload(context.Background(), "srv", RouteConfig{
		URL:       fake.srv.URL,
		Transport: "http",
		Headers:   map[string]string{"X-Auth": "abc"},
		Enabled:   true,
	}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	result, err := r.RawRequest(context.Background(), "srv", "", "tools/call",
		map[string]any{"name": "echo"}, 7)
	if err != nil {
		t.Fatalf("RawRequest: %v", err)
	}
	m, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("result = %#v, want object", result)
	}
	content, _ := m["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("content = %#v", m["content"])
	}

	// The downstream must see the exact id, method, params and headers.
	var call *capturedRequest
	for _, req := range fake.requestsFor("tools/call") {
		r := req
		call = &r
	}
	if call == nil {
		t.Fatal("tools/call not received downstream")
	}
	if call.ID.(float64) != 7 {
		t.Fatalf("id = %v, want 7", call.ID)
	}
	if call.Params["name"] != "echo" {
		t.Fatalf("params = %+v", call.Params)
	}
	if call.Headers.Get("X-Auth") != "abc" {
		t.Fatalf("header not forwarded: %q", call.Headers.Get("X-Auth"))
	}
}

func TestRawRequestDownstreamRPCError(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	fake.setRPCOverride(func(method string, id any, params map[string]any) (any, *jsonRPCError, string) {
		if method == "tools/call" {
			return nil, &jsonRPCError{Code: -32001, Message: "boom"}, ""
		}
		return nil, nil, ""
	})
	r := New()
	if err := r.Reload(context.Background(), "srv", RouteConfig{URL: fake.srv.URL, Transport: "http", Enabled: true}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	_, err := r.RawRequest(context.Background(), "srv", "", "tools/call", nil, 1)
	if err == nil {
		t.Fatal("expected downstream error")
	}
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) {
		t.Fatalf("error type = %T, want *RPCError", err)
	}
	if rpcErr.Code != -32001 || rpcErr.Message != "boom" {
		t.Fatalf("RPCError = %+v", rpcErr)
	}
	if !strings.Contains(rpcErr.Error(), "-32001") || !strings.Contains(rpcErr.Error(), "boom") {
		t.Fatalf("RPCError.Error() = %q", rpcErr.Error())
	}
}

func TestRawRequestSSEResponse(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	// Some MCP servers answer with a single-event SSE stream instead of JSON.
	fake.setRPCOverride(func(method string, id any, params map[string]any) (any, *jsonRPCError, string) {
		if method == "tools/call" {
			payload, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0", "id": id,
				"result": map[string]any{"content": []any{map[string]any{"type": "text", "text": "sse"}}},
			})
			return nil, nil, "event: message\ndata: " + string(payload) + "\n\n"
		}
		return nil, nil, ""
	})
	r := New()
	if err := r.Reload(context.Background(), "srv", RouteConfig{URL: fake.srv.URL, Transport: "http", Enabled: true}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	result, err := r.RawRequest(context.Background(), "srv", "", "tools/call", nil, 3)
	if err != nil {
		t.Fatalf("RawRequest: %v", err)
	}
	m := result.(map[string]any)
	if m["content"] == nil {
		t.Fatalf("SSE result not parsed: %#v", result)
	}
}

func TestRawRequestRoutingErrors(t *testing.T) {
	t.Parallel()
	fake := newFakeMCP(t)
	r := New()
	if err := r.Reload(context.Background(), "srv", RouteConfig{URL: fake.srv.URL, Transport: "http", Enabled: true}); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	if _, err := r.RawRequest(context.Background(), "missing", "", "tools/list", nil, 1); err == nil ||
		!strings.Contains(err.Error(), "unknown server") {
		t.Fatalf("unknown server error = %v", err)
	}
	if _, err := r.RawRequest(context.Background(), "missing", "pod", "tools/list", nil, 1); err == nil {
		t.Fatal("expected error for unknown server with pod")
	}
}

func TestRawRequestUnparseableBody(t *testing.T) {
	t.Parallel()
	// Intercept at the transport level: answer with garbage that is neither
	// JSON nor SSE.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, "this is not json and not SSE")
	}))
	t.Cleanup(srv.Close)

	r := New()
	// A 200 whose body is not an initialize result is not a connection: the
	// handshake result is parsed, exactly as the TypeScript client does, so the
	// server never reaches "connected" and later calls cannot be attempted.
	err := r.Reload(context.Background(), "srv", RouteConfig{URL: srv.URL, Transport: "http", Enabled: true})
	if err == nil || !strings.Contains(err.Error(), "not an MCP handshake") {
		t.Fatalf("Reload error = %v, want a handshake failure", err)
	}
	snapshot := r.Get("srv")
	if snapshot == nil || snapshot.Status == StatusConnected {
		t.Fatalf("snapshot = %+v, want a non-connected status", snapshot)
	}
}

// TestJSONRPCIDsEqualIsTypeStrict pins the id comparison used when a response is
// matched to its request.
//
// JSON-RPC ids are a string, a number or null, and the reply has to agree on the
// type: a downstream echoing the string "1" is not answering the request with id
// 1. The previous implementation compared `fmt.Sprintf("%v")` renderings, which
// made those two equal and let a mismatched response be handed to the caller as
// the result of its call.
func TestJSONRPCIDsEqualIsTypeStrict(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		got   any
		want  any
		equal bool
	}{
		{"same number, different Go type", int64(1), 1, true},
		{"decoded float64 number", float64(7), int64(7), true},
		{"json.Number", json.Number("7"), 7, true},
		{"string id vs number id", "1", int64(1), false},
		{"number id vs string id", int64(1), "1", false},
		{"same string id", "abc", "abc", true},
		{"null matches null", nil, nil, true},
		{"null does not match a string", nil, "", false},
		{"null does not match a number", 0, nil, false},
		{"fractional number", 1.5, 1.5, true},
		{"fractional number is not the integer", 1.5, 1, false},
		{"unsupported type matches nothing", true, "true", false},
		// A large integral id must render the same on both sides of the
		// comparison. The SDK coerces the JSON number to an int64 (MakeID), so
		// the decoded float64 here has to produce the same decimal string;
		// 'g' produced "5e+18" and the response was silently skipped until the
		// call deadline. See TestLargeIntegralIDComparesAcrossShapes.
		{"large integral id vs the SDK int64", float64(5e18), int64(5000000000000000000), true},
		{"large integral id vs its decimal spelling", float64(5e18), json.Number("5000000000000000000"), true},
		{"large integral id vs the short spelling", float64(5e18), "5e+18", false},
		{"negative large integral id", float64(-5e18), int64(-5000000000000000000), true},
		{"negative zero is zero", math.Copysign(0, -1), 0, true},
		// 2^62 was the old cutoff, and its shortest round-tripping decimal
		// (4611686018427388000) is not its value, so it pins the exact int64
		// rendering rather than a shortest-decimal one.
		{"integral id at the old cutoff", float64(1 << 62), int64(1 << 62), true},
		{"largest integral id in int64 range", float64(1<<63 - 1024), int64(1<<63 - 1024), true},
		// A non-integral id is not an integer id (see
		// TestLargeIntegralIDComparesAcrossShapes for the rendering itself).
		{"non-integral id stays unequal", 2.5, 2, false},
		{"non-integral id is not its decimal string", 1.5, "1.5", false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := jsonRPCIDsEqual(testCase.got, testCase.want); got != testCase.equal {
				t.Errorf("jsonRPCIDsEqual(%#v, %#v) = %v, want %v", testCase.got, testCase.want, got, testCase.equal)
			}
		})
	}
}

// TestLargeIntegralIDComparesAcrossShapes pins the two sides of the comparison
// for an id at or above the old 2^62 cutoff.
//
// The response side is an int64: the SDK's MakeID coerces a JSON number with
// `int64(v)`, and exchange writes the request out of that same int64, so the id
// travels and comes back in its exact int64 form. The request side may still be
// the decoded float64. Rendering an integral float64 with 'g' produced `5e+18`
// there, the two never compared equal, and the matching response was skipped
// until the call deadline.
//
// The canonical form is therefore the exact int64 decimal, with no cutoff —
// NOT `strconv.FormatFloat(typed, 'f', -1, 64)`, which is the obvious-looking
// variant but keeps the shortest digits that round-trip: it renders 2^62 as
// 4611686018427388000 while the id on the wire is exactly 4611686018427387904,
// so it would still skip the response. Only values whose shortest decimal
// happens to be the exact integer (5e18 is one) agree under 'f'.
func TestLargeIntegralIDComparesAcrossShapes(t *testing.T) {
	t.Parallel()

	for _, testCase := range []struct {
		name        string
		value       float64
		wantDecimal string
	}{
		// Exactly representable, and its shortest decimal is its value.
		{"5e18", 5e18, "5000000000000000000"},
		// The old cutoff: shortest decimal 4611686018427388000 != value.
		{"2^62", 1 << 62, "4611686018427387904"},
		// The largest float64 still below 2^63 (int64 overflow).
		{"2^63-1024", 1<<63 - 1024, "9223372036854774784"},
		{"-5e18", -5e18, "-5000000000000000000"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if kind, got := jsonIDShape(testCase.value); kind != "number" || got != testCase.wantDecimal {
				t.Fatalf("jsonIDShape(%v) = (%q, %q), want (number, %q)", testCase.value, kind, got, testCase.wantDecimal)
			}
			var asInt int64 = int64(testCase.value)
			if !jsonRPCIDsEqual(testCase.value, asInt) {
				t.Errorf("an integral id must compare equal to the int64 the SDK derives from it (%d)", asInt)
			}
			if !jsonRPCIDsEqual(json.Number(testCase.wantDecimal), asInt) {
				t.Error("the same id decoded as a json.Number must compare equal too")
			}
			// Equality is still type-strict: the decimal *string* is a different id.
			if jsonRPCIDsEqual(testCase.value, testCase.wantDecimal) {
				t.Error("a string id must not match the numeric id with the same digits")
			}
		})
	}

	// An integral value outside int64 has no int64 form the SDK could have
	// derived; it must not wrap into a bogus id that some response could match.
	huge := 1e30
	kind, got := jsonIDShape(huge)
	if kind != "number" {
		t.Fatalf("jsonIDShape(1e30) kind = %q, want number", kind)
	}
	if parsed, err := strconv.ParseFloat(got, 64); err != nil || parsed != huge {
		t.Errorf("jsonIDShape(1e30) = %q, want a faithful rendering rather than an int64 wrap", got)
	}

	// The fix is scoped to integral values: a non-integral id keeps the shortest
	// 'g' rendering it had before, so JS `===`-style semantics do not change.
	for _, testCase := range []struct {
		value float64
		want  string
	}{{1.5, "1.5"}, {0.1, "0.1"}, {1234.5678, "1234.5678"}} {
		if kind, got := jsonIDShape(testCase.value); kind != "number" || got != testCase.want {
			t.Errorf("jsonIDShape(%v) = (%q, %q), want (number, %q)", testCase.value, kind, got, testCase.want)
		}
	}
	if jsonRPCIDsEqual(2.5, 2) {
		t.Error("a non-integral id must not compare equal to an integer id")
	}
	if !jsonRPCIDsEqual(2.5, 2.5) {
		t.Error("the same non-integral id must still compare equal to itself")
	}
}

// TestLargeIntegralIDMatchesDownstreamEcho drives the whole path: a caller id
// above the old cutoff, a downstream echoing it, and the SDK's int64 coercion on
// the way back.
//
// The request timeout is short on purpose: with the old 'g' rendering the
// response never matched, so this call spun until the deadline and failed —
// the test fails fast instead of hanging for the default 60s.
func TestLargeIntegralIDMatchesDownstreamEcho(t *testing.T) {
	t.Parallel()
	// 2^62 is the case the shortest-decimal rendering gets wrong (it would write
	// 4611686018427388000); the downstream echoes the number it received.
	for _, id := range []float64{5e18, 1 << 62} {
		fake := newFakeMCP(t)
		fake.setRPCOverride(func(method string, got any, _ map[string]any) (any, *jsonRPCError, string) {
			if method == "tools/call" {
				return map[string]any{"echoedId": got}, nil, ""
			}
			return nil, nil, ""
		})

		r := New(WithRequestTimeout(2 * time.Second))
		if err := r.Reload(t.Context(), "srv", RouteConfig{URL: fake.srv.URL, Transport: "http", Enabled: true}); err != nil {
			t.Fatalf("Reload: %v", err)
		}

		result, err := r.RawRequest(t.Context(), "srv", "", "tools/call", nil, id)
		if err != nil {
			t.Fatalf("RawRequest with id %v: %v (the response id did not match the request id)", id, err)
		}
		if echoed, ok := result.(map[string]any)["echoedId"].(float64); !ok || echoed != id {
			t.Fatalf("id %v: result = %#v", id, result)
		}
	}
}
