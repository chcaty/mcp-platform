package gateway

import (
	"reflect"
	"testing"

	"github.com/mcp-platform/contracts"
)

// --- resources / prompts ---------------------------------------------------

func TestServeMCPResources(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	h, _ := newHarness(t, downstream, allAccess)

	_, env := doServe(t, h, "resources/list", `{"jsonrpc":"2.0","id":1,"method":"resources/list"}`, testUser(), "r", "srv-1")
	assertEnvelope(t, env, 1)
	resources := env["result"].(map[string]any)["resources"].([]any)
	if len(resources) != 1 {
		t.Fatalf("resources = %#v", resources)
	}
	res := resources[0].(map[string]any)
	if res["uri"] != "res://doc" || res["name"] != "Doc" || res["mimeType"] != "text/markdown" {
		t.Fatalf("resource = %#v", res)
	}

	_, env = doServe(t, h, "resources/read",
		`{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"res://doc"}}`,
		testUser(), "r", "srv-1")
	assertEnvelope(t, env, 2)
	result := env["result"].(map[string]any)
	if result["contents"] == nil {
		t.Fatalf("resources/read result = %#v", result)
	}

	_, env = doServe(t, h, "resources/read",
		`{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"res://missing"}}`,
		testUser(), "r", "srv-1")
	errObj := env["error"].(map[string]any)
	if int(errObj["code"].(float64)) != -32602 {
		t.Fatalf("unknown resource error = %#v", errObj)
	}
	if data, ok := errObj["data"].(map[string]any); !ok || data["uri"] != "res://missing" {
		t.Fatalf("unknown resource omitted its standard URI data: %#v", errObj)
	}
}

func TestServeMCPPrompts(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	h, _ := newHarness(t, downstream, allAccess)

	_, env := doServe(t, h, "prompts/list", `{"jsonrpc":"2.0","id":1,"method":"prompts/list"}`, testUser(), "r", "srv-1")
	prompts := env["result"].(map[string]any)["prompts"].([]any)
	if len(prompts) != 1 || prompts[0].(map[string]any)["name"] != "greet" {
		t.Fatalf("prompts = %#v", prompts)
	}

	_, env = doServe(t, h, "prompts/get",
		`{"jsonrpc":"2.0","id":2,"method":"prompts/get","params":{"name":"greet"}}`,
		testUser(), "r", "srv-1")
	assertEnvelope(t, env, 2)
	if env["result"].(map[string]any)["messages"] == nil {
		t.Fatalf("prompts/get result = %#v", env["result"])
	}

	_, env = doServe(t, h, "prompts/get",
		`{"jsonrpc":"2.0","id":3,"method":"prompts/get","params":{"name":"missing"}}`,
		testUser(), "r", "srv-1")
	if int(env["error"].(map[string]any)["code"].(float64)) != -32602 {
		t.Fatalf("unknown prompt error = %#v", env["error"])
	}
}

// TestServeMCPAggregateListsPassThroughDescriptorMembers pins the passthrough of
// the MCP members the Gateway does not route on.
//
// The aggregate lists used to rebuild a fixed key set from the typed struct, so
// a prompt's `arguments` (what a client renders its form from) and a resource's
// `title`/`annotations`/`size`/`_meta` were dropped, and a missing `name` became
// `"name":""` instead of being absent. The TypeScript Gateway returned the
// advertised object unchanged.
func TestServeMCPAggregateListsPassThroughDescriptorMembers(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	downstream.setResources([]map[string]any{
		{
			"uri":         "res://rich",
			"name":        "Rich",
			"title":       "Rich resource",
			"description": "A resource carrying optional members",
			"size":        42,
			"annotations": map[string]any{"audience": []any{"user"}},
			"_meta":       map[string]any{"build": "current"},
		},
		// A downstream may omit `name`: the key must stay absent rather than
		// becoming an empty string.
		{"uri": "res://anonymous", "mimeType": "text/plain"},
	})
	downstream.setPrompts([]map[string]any{{
		"name":        "summarize",
		"title":       "Summarize",
		"description": "Summarize a document",
		"arguments": []any{
			map[string]any{"name": "doc", "description": "Document to summarize", "required": true},
		},
		"_meta": map[string]any{"build": "current"},
	}})
	h, _ := newHarness(t, downstream, allAccess)

	_, env := doServe(t, h, "resources/list", `{"jsonrpc":"2.0","id":1,"method":"resources/list"}`, testUser(), "r", "srv-1")
	resources := env["result"].(map[string]any)["resources"].([]any)
	if len(resources) != 2 {
		t.Fatalf("resources = %#v", resources)
	}
	rich := resources[0].(map[string]any)
	for key, want := range map[string]any{
		"uri":         "res://rich",
		"title":       "Rich resource",
		"description": "A resource carrying optional members",
		"size":        float64(42),
		"annotations": map[string]any{"audience": []any{"user"}},
		"_meta":       map[string]any{"build": "current"},
	} {
		if !reflect.DeepEqual(rich[key], want) {
			t.Errorf("resource %q = %#v, want %#v (descriptor members must pass through)", key, rich[key], want)
		}
	}
	anonymous := resources[1].(map[string]any)
	if _, present := anonymous["name"]; present {
		t.Errorf("resource with no advertised name = %#v, want no \"name\" key", anonymous)
	}
	if anonymous["mimeType"] != "text/plain" {
		t.Errorf("anonymous resource = %#v, want it to keep mimeType", anonymous)
	}

	_, env = doServe(t, h, "prompts/list", `{"jsonrpc":"2.0","id":2,"method":"prompts/list"}`, testUser(), "r", "srv-1")
	prompts := env["result"].(map[string]any)["prompts"].([]any)
	if len(prompts) != 1 {
		t.Fatalf("prompts = %#v", prompts)
	}
	prompt := prompts[0].(map[string]any)
	wantArguments := []any{map[string]any{"name": "doc", "description": "Document to summarize", "required": true}}
	if !reflect.DeepEqual(prompt["arguments"], wantArguments) {
		t.Errorf("prompt arguments = %#v, want %#v", prompt["arguments"], wantArguments)
	}
	if prompt["title"] != "Summarize" || !reflect.DeepEqual(prompt["_meta"], map[string]any{"build": "current"}) {
		t.Errorf("prompt = %#v, want title and _meta preserved", prompt)
	}
}

// --- dynamic resource ownership --------------------------------------------

// TestServeMCPLearnsAndResolvesLinkedResources walks the dynamic-resource chain:
// a tool result carrying a resource_link that never appeared in
// `resources/list` must become readable afterwards, and must be routed to the
// server that produced it.
//
// Before the learned store was wired, `resources/read` could only resolve a URI
// already present in the snapshot, so every generated file was unreachable.
func TestServeMCPLearnsAndResolvesLinkedResources(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	downstream.setToolResult("echo", map[string]any{
		"content": []any{
			map[string]any{"type": "text", "text": "generated"},
			map[string]any{"type": "resource_link", "uri": "file:///generated/report.csv"},
		},
	})
	h, reg := newHarness(t, downstream, allAccess)

	// The URI is not declared anywhere.
	_, env := doServe(t, h, "", `{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"file:///generated/report.csv"}}`,
		testUser(), "r", "srv-1")
	if env["error"] == nil {
		t.Fatal("an unlearned URI must not resolve")
	}

	// A tool call returns it as a resource_link.
	_, env = doServe(t, h, "", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"echo"}}`,
		testUser(), "r", "srv-1")
	if env["error"] != nil {
		t.Fatalf("tools/call failed: %#v", env["error"])
	}

	// It now resolves, and the read is routed to the producing server.
	readCount := func() int { return len(downstream.seen("resources/read")) }
	before := readCount()
	_, env = doServe(t, h, "", `{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"file:///generated/report.csv"}}`,
		testUser(), "r", "srv-1")
	if env["error"] != nil {
		t.Fatalf("the learned URI must resolve: %#v", env["error"])
	}
	if readCount() != before+1 {
		t.Fatalf("the read was not forwarded to the owning server")
	}
	_ = reg
}

// TestLearnedResourceRoutingIsScopedToTheIdentity pins the privacy property: one
// user's generated-resource routing must never be visible to another.
func TestLearnedResourceRoutingIsScopedToTheIdentity(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	downstream.setToolResult("echo", map[string]any{
		"content": []any{map[string]any{"type": "resource_link", "uri": "file:///generated/private.csv"}},
	})
	h, _ := newHarness(t, downstream, allAccess)

	alice := testUser()
	if _, env := doServe(t, h, "", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`, alice, "r", "srv-1"); env["error"] != nil {
		t.Fatalf("tools/call failed: %#v", env["error"])
	}
	if _, env := doServe(t, h, "", `{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"file:///generated/private.csv"}}`, alice, "r", "srv-1"); env["error"] != nil {
		t.Fatalf("the owner must resolve its own URI: %#v", env["error"])
	}

	// A different subject (and a different issuer) must not resolve it.
	other := &contracts.UserContext{Subject: "bob", Username: "bob", Issuer: alice.Issuer,
		Groups: alice.Groups, Roles: alice.Roles}
	if _, env := doServe(t, h, "", `{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"file:///generated/private.csv"}}`, other, "r", "srv-1"); env["error"] == nil {
		t.Fatal("another identity must not resolve a learned URI")
	}
	otherIssuer := &contracts.UserContext{Subject: alice.Subject, Username: alice.Username, Issuer: "https://elsewhere",
		Groups: alice.Groups, Roles: alice.Roles}
	if _, env := doServe(t, h, "", `{"jsonrpc":"2.0","id":4,"method":"resources/read","params":{"uri":"file:///generated/private.csv"}}`, otherIssuer, "r", "srv-1"); env["error"] == nil {
		t.Fatal("the issuer is part of the identity")
	}
}

// TestAppResourceReadsFallBackToTheBaseURI pins the MCP Apps rule: the HTML
// resource URI is versioned with a cache-busting query, and a host may hold any
// build, so an exact miss must still find the publishing server.
func TestAppResourceReadsFallBackToTheBaseURI(t *testing.T) {
	t.Parallel()
	downstream := newFakeDownstream(t)
	downstream.setTools([]map[string]any{{
		"name": "app", "description": "An app", "inputSchema": map[string]any{"type": "object"},
		"_meta": map[string]any{"ui": map[string]any{"resourceUri": "ui://server/app.html?build=old"}},
	}})
	h, _ := newHarness(t, downstream, allAccess)

	// A different build of the same App URI still resolves.
	_, env := doServe(t, h, "", `{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"ui://server/app.html?build=new"}}`,
		testUser(), "r", "srv-1")
	if env["error"] != nil {
		t.Fatalf("an App base URI must resolve: %#v", env["error"])
	}
	if len(downstream.seen("resources/read")) != 1 {
		t.Fatal("the read was not forwarded")
	}

	// A non-ui URI keeps exact matching: a generated file is never resolved by a
	// stripped URI.
	if _, env := doServe(t, h, "", `{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"file:///generated/report.csv?v=2"}}`,
		testUser(), "r", "srv-1"); env["error"] == nil {
		t.Fatal("a versioned generated file must not resolve by its base URI")
	}
}
