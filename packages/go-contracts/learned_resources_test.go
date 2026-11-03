package contracts

import (
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"strings"
	"testing"
)

func TestLearnedResourceKeyIsScopedToTheIdentity(t *testing.T) {
	t.Parallel()
	alice := &UserContext{Issuer: "https://issuer", Subject: "alice"}
	bob := &UserContext{Issuer: "https://issuer", Subject: "bob"}
	uri := "file:///generated/report.csv"

	aliceKey := LearnedResourceKey(alice, uri, "")
	if !IsLearnedResourceKey(aliceKey) {
		t.Fatalf("key %q is not a sha256 hex digest", aliceKey)
	}
	// The digest must match the TypeScript construction exactly, or a mixed
	// deployment would keep two disjoint routing tables.
	want := sha256.Sum256([]byte("https://issuer\x00alice\x00" + uri))
	if aliceKey != hex.EncodeToString(want[:]) {
		t.Fatalf("key = %q, want the TS construction", aliceKey)
	}

	// Two users must never share a key: ownership is per identity.
	if LearnedResourceKey(bob, uri, "") == aliceKey {
		t.Fatal("different subjects must not share a key")
	}
	// A different issuer with the same subject is a different identity too.
	other := &UserContext{Issuer: "https://other", Subject: "alice"}
	if LearnedResourceKey(other, uri, "") == aliceKey {
		t.Fatal("the issuer is part of the identity")
	}
	// A publication scope changes the key, so a scoped call never resolves
	// through an unscoped one.
	if LearnedResourceKey(alice, uri, "grant-1") == aliceKey {
		t.Fatal("a scope must change the key")
	}

	// The scope separator is a NUL, exactly as in learnedResourceKey().
	scoped := sha256.Sum256([]byte("https://issuer\x00alice\x00grant-1\x00" + uri))
	if got := LearnedResourceKey(alice, uri, "grant-1"); got != hex.EncodeToString(scoped[:]) {
		t.Fatalf("scoped key = %q, want %q", got, hex.EncodeToString(scoped[:]))
	}
}

func TestRuntimeResourceOwnerValidationAndMerge(t *testing.T) {
	key := strings.Repeat("a", 64)
	target := strings.Repeat("b", 43)
	for _, test := range []struct {
		name   string
		fields map[string]any
		valid  bool
	}{
		{name: "replica", fields: map[string]any{"podId": "pod-b", "targetId": target}, valid: true},
		{name: "single address", fields: map[string]any{"targetId": target}, valid: true},
		{name: "legacy", valid: true},
		{name: "unbound replica", fields: map[string]any{"podId": "pod-b"}},
		{name: "bad digest", fields: map[string]any{"targetId": "endpoint"}},
		{name: "numeric target", fields: map[string]any{"targetId": 1}},
		{name: "numeric replica", fields: map[string]any{"podId": 1, "targetId": target}},
	} {
		t.Run(test.name, func(t *testing.T) {
			entry := map[string]any{"key": key, "serverId": "server", "ttlMs": float64(1000)}
			for field, value := range test.fields {
				entry[field] = value
			}
			if got := IsLearnedResourcePush(map[string]any{"entries": []any{entry}}); got != test.valid {
				t.Fatalf("valid=%v, want %v", got, test.valid)
			}
		})
	}
	owner := LearnedResourceOwner{ServerID: "server", PodID: "pod-b", TargetID: target}
	merged := MergeLearnedResourceOwners([]LearnedResourceOwner{{ServerID: "server"}, owner}, []LearnedResourceOwner{owner, {ServerID: "other"}})
	want := []LearnedResourceOwner{{ServerID: "other"}, owner}
	if !reflect.DeepEqual(merged, want) {
		t.Fatalf("owners=%v, want %v", merged, want)
	}
}

func TestRuntimeResourceSchemaAndRetentionAreAdditiveAndBounded(t *testing.T) {
	statements, err := LearnedResourceStatements("custom.learned")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(statements, "\n")
	for _, want := range []string{"CREATE TABLE IF NOT EXISTS custom.learned_target", "PRIMARY KEY (resource_key, server_id, pod_id, target_id)"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q: %s", want, joined)
		}
	}
	if strings.Contains(joined, "DROP ") || strings.Contains(joined, "ALTER ") {
		t.Fatalf("destructive resource migration: %s", joined)
	}
	grants, err := LearnedResourceGrantSQL("custom.learned", "gateway")
	if err != nil || !strings.Contains(strings.Join(grants, "\n"), "ON custom.learned_target TO gateway") {
		t.Fatalf("runtime table grant missing: %v %v", grants, err)
	}
	retention, err := LearnedResourceRetentionSQL("custom.learned")
	if err != nil || len(retention) != 2 {
		t.Fatalf("retention=%v %v", retention, err)
	}
	for _, statement := range retention {
		for _, want := range []string{"custom.learned_target", "OFFSET 5000", "LIMIT 500", "SKIP LOCKED"} {
			if !strings.Contains(statement, want) {
				t.Fatalf("missing %q: %s", want, statement)
			}
		}
	}
}

func TestIsLearnedResourcePush(t *testing.T) {
	t.Parallel()
	key := LearnedResourceKey(&UserContext{Issuer: "i", Subject: "s"}, "file:///a", "")
	valid := map[string]any{"entries": []any{map[string]any{
		"key": key, "serverId": "srv-1", "ttlMs": float64(60000),
	}}}
	if !IsLearnedResourcePush(valid) {
		t.Fatal("a valid push must be accepted")
	}
	// An empty batch is structurally valid.
	if !IsLearnedResourcePush(map[string]any{"entries": []any{}}) {
		t.Fatal("an empty entry list is a valid push")
	}

	for name, malformed := range map[string]any{
		"not an object":    "entries",
		"missing entries":  map[string]any{},
		"entries not list": map[string]any{"entries": "nope"},
		"entry not object": map[string]any{"entries": []any{"nope"}},
		"short key": map[string]any{"entries": []any{map[string]any{
			"key": "abcd", "serverId": "srv-1", "ttlMs": float64(1)}}},
		"uppercase key": map[string]any{"entries": []any{map[string]any{
			"key": "ABCDEF" + key[6:], "serverId": "srv-1", "ttlMs": float64(1)}}},
		"empty server id": map[string]any{"entries": []any{map[string]any{
			"key": key, "serverId": "", "ttlMs": float64(1)}}},
		"string ttl": map[string]any{"entries": []any{map[string]any{
			"key": key, "serverId": "srv-1", "ttlMs": "60000"}}},
		"zero ttl": map[string]any{"entries": []any{map[string]any{
			"key": key, "serverId": "srv-1", "ttlMs": float64(0)}}},
		"negative ttl": map[string]any{"entries": []any{map[string]any{
			"key": key, "serverId": "srv-1", "ttlMs": float64(-1)}}},
	} {
		if IsLearnedResourcePush(malformed) {
			t.Errorf("%s: must be rejected", name)
		}
	}
}

func TestLinkedResourceUris(t *testing.T) {
	t.Parallel()
	result := map[string]any{"content": []any{
		map[string]any{"type": "text", "text": "hi"},
		map[string]any{"type": "resource_link", "uri": "file:///a.csv"},
		map[string]any{"type": "resource_link", "uri": "file:///b.csv"},
		// Duplicates collapse.
		map[string]any{"type": "resource_link", "uri": "file:///a.csv"},
		// A non-string URI and an empty one are ignored.
		map[string]any{"type": "resource_link", "uri": 7},
		map[string]any{"type": "resource_link", "uri": ""},
		// An over-long URI is dropped rather than stored.
		map[string]any{"type": "resource_link", "uri": string(make([]byte, 9000))},
		"not a block",
	}}
	got := LinkedResourceUris(result)
	if len(got) != 2 || got[0] != "file:///a.csv" || got[1] != "file:///b.csv" {
		t.Fatalf("uris = %v, want the two distinct resource_link URIs", got)
	}

	for _, none := range []any{nil, "text", 7, map[string]any{}, map[string]any{"content": "nope"}} {
		if uris := LinkedResourceUris(none); len(uris) != 0 {
			t.Errorf("%#v must yield no URIs, got %v", none, uris)
		}
	}
}

func TestAppResourceUrisAndBaseUri(t *testing.T) {
	t.Parallel()
	meta := map[string]any{
		"ui":                    map[string]any{"resourceUri": "ui://server/app.html?build=1"},
		"ui/resourceUri":        "ui://server/other.html",
		"openai/outputTemplate": "ui://server/template.html",
	}
	got := AppResourceURIs(meta)
	if len(got) != 3 || got[0] != "ui://server/app.html?build=1" {
		t.Fatalf("app uris = %v", got)
	}
	// Duplicates collapse, and a non-string entry is ignored.
	duplicated := map[string]any{"ui": map[string]any{"resourceUri": "ui://a"}, "ui/resourceUri": "ui://a"}
	if got := AppResourceURIs(duplicated); len(got) != 1 {
		t.Fatalf("duplicates must collapse: %v", got)
	}
	if got := AppResourceURIs(nil); len(got) != 0 {
		t.Fatalf("no meta must yield no uris: %v", got)
	}

	// A versioned App URI resolves by its base; a generated file does not.
	if got := AppBaseURI("ui://server/app.html?build=abc"); got != "ui://server/app.html" {
		t.Fatalf("base uri = %q", got)
	}
	if got := AppBaseURI("ui://server/app.html#frag"); got != "ui://server/app.html" {
		t.Fatalf("base uri = %q", got)
	}
	if got := AppBaseURI("file:///generated/report.csv?v=2"); got != "file:///generated/report.csv?v=2" {
		t.Fatalf("a non-ui URI keeps exact matching, got %q", got)
	}
}
