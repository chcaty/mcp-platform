package contracts_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/mcp-platform/contracts"
)

// The document-shape tests below pin the structural requirements the deleted
// TypeScript `isRoutesDocument`/`isRouteServerEntry`
// (git show da895eb^:packages/contracts/src/gateway-control.ts) enforced on every
// accepted snapshot, and that the Go port had dropped to "revision > 0,
// version == 1, grants and servers non-nil".
//
// The point of the fix is that the legacy last-known-good path and the
// received-snapshot path share ONE helper, so this file asserts both paths for
// every case: a document rejected on one and accepted on the other is the drift
// the helper exists to prevent.

// routesDocumentValue is a minimal document that satisfies every structural
// requirement: the baseline each negative case changes by one thing.
func routesDocumentValue() map[string]any {
	return map[string]any{
		"version":      1,
		"generatedAt":  "2026-01-01T00:00:00.000Z",
		"grants":       []any{},
		"claimMapping": map[string]any{},
		"servers": map[string]any{
			"srv-a": map[string]any{
				"displayName": "A",
				"url":         "http://127.0.0.1:1/mcp",
				"transport":   "http",
				"expose":      true,
			},
		},
		"publications": map[string]any{},
	}
}

// serverEntry returns the baseline's single server entry, for a case that changes
// one member of it.
func serverEntry(document map[string]any) map[string]any {
	return document["servers"].(map[string]any)["srv-a"].(map[string]any)
}

// shapePathErrors decodes a document into the same two envelopes the Gateway
// uses — the unversioned legacy last-known-good file and a versioned wire
// snapshot — and returns what each path reports for it.
//
// A document the typed decode refuses (a wrong JSON type for a typed member) is
// reported as an error by the decoder itself: that is the rejection the real
// caller sees (the Gateway fails the snapshot before validation). Absent members
// and null cannot be told apart by the typed value, which is exactly why the
// shape check reads the received bytes.
func shapePathErrors(t *testing.T, document string) (legacyErr, receivedErr error) {
	t.Helper()
	checksum, err := contracts.DocumentChecksumJSON(json.RawMessage(document))
	if err != nil {
		t.Fatalf("checksum the document %s: %v", document, err)
	}
	decode := func(raw string) (*contracts.GatewaySnapshot, error) {
		var snapshot contracts.GatewaySnapshot
		if err := json.Unmarshal([]byte(raw), &snapshot); err != nil {
			return nil, err
		}
		return &snapshot, nil
	}

	legacyRaw := fmt.Sprintf(`{"revision":5,"document":%s,"checksumSha256":%q}`, document, checksum)
	if legacy, err := decode(legacyRaw); err != nil {
		legacyErr = err
	} else {
		legacyErr = contracts.ValidateLegacySnapshot(legacy)
	}

	receivedRaw := fmt.Sprintf(`{"apiVersion":%q,"kind":%q,"revision":5,"document":%s,"checksumSha256":%q}`,
		contracts.GatewayControlAPIVersion, contracts.GatewaySnapshotKind, document, checksum)
	if received, err := decode(receivedRaw); err != nil {
		receivedErr = err
	} else {
		receivedErr = contracts.ValidateReceivedSnapshot(received)
	}
	return legacyErr, receivedErr
}

// TestRoutesDocumentShapeIsEnforcedOnBothPaths is the negative half: every
// document below is one change away from the pinned baseline, and both paths
// must refuse it.
func TestRoutesDocumentShapeIsEnforcedOnBothPaths(t *testing.T) {
	// The baseline itself, encoded the same way every case is, must pass both
	// paths: otherwise the rejections below would prove nothing.
	baseline, err := json.Marshal(routesDocumentValue())
	if err != nil {
		t.Fatalf("marshal baseline: %v", err)
	}
	if legacyErr, receivedErr := shapePathErrors(t, string(baseline)); legacyErr != nil || receivedErr != nil {
		t.Fatalf("the baseline routes document was rejected: legacy=%v received=%v", legacyErr, receivedErr)
	}

	cases := []struct {
		name   string
		mutate func(document map[string]any)
	}{
		{"version 2", func(d map[string]any) { d["version"] = 2 }},
		{"version missing", func(d map[string]any) { delete(d, "version") }},
		{"generatedAt missing", func(d map[string]any) { delete(d, "generatedAt") }},
		{"generatedAt not a string", func(d map[string]any) { d["generatedAt"] = 1 }},
		{"generatedAt null", func(d map[string]any) { d["generatedAt"] = nil }},
		{"grants missing", func(d map[string]any) { delete(d, "grants") }},
		{"grants null", func(d map[string]any) { d["grants"] = nil }},
		{"grants an object", func(d map[string]any) { d["grants"] = map[string]any{} }},
		{"claimMapping missing", func(d map[string]any) { delete(d, "claimMapping") }},
		{"claimMapping null", func(d map[string]any) { d["claimMapping"] = nil }},
		{"claimMapping false", func(d map[string]any) { d["claimMapping"] = false }},
		{"publications not an object", func(d map[string]any) { d["publications"] = "none" }},
		{"publications an array", func(d map[string]any) { d["publications"] = []any{} }},
		{"servers missing", func(d map[string]any) { delete(d, "servers") }},
		{"servers null", func(d map[string]any) { d["servers"] = nil }},
		{"server entry not an object", func(d map[string]any) {
			d["servers"] = map[string]any{"srv-a": "http://127.0.0.1:1/mcp"}
		}},
		{"server entry null", func(d map[string]any) {
			d["servers"] = map[string]any{"srv-a": nil}
		}},
		{"server transport missing", func(d map[string]any) { delete(serverEntry(d), "transport") }},
		{"server transport not http", func(d map[string]any) { serverEntry(d)["transport"] = "ws" }},
		{"server transport null", func(d map[string]any) { serverEntry(d)["transport"] = nil }},
		{"server expose missing", func(d map[string]any) { delete(serverEntry(d), "expose") }},
		{"server expose not a boolean", func(d map[string]any) { serverEntry(d)["expose"] = "true" }},
		{"server displayName missing", func(d map[string]any) { delete(serverEntry(d), "displayName") }},
		{"server displayName empty", func(d map[string]any) { serverEntry(d)["displayName"] = "" }},
		{"server displayName not a string", func(d map[string]any) { serverEntry(d)["displayName"] = 7 }},
		{"server not routable", func(d map[string]any) { delete(serverEntry(d), "url") }},
		{"server url empty and no pods", func(d map[string]any) {
			serverEntry(d)["url"] = ""
			serverEntry(d)["pods"] = []any{}
		}},
		{"server pods empty and no url", func(d map[string]any) {
			delete(serverEntry(d), "url")
			serverEntry(d)["pods"] = []any{}
		}},
		{"pod entry not an object", func(d map[string]any) {
			serverEntry(d)["pods"] = []any{"http://127.0.0.1:1/mcp"}
		}},
		{"pod url missing", func(d map[string]any) {
			serverEntry(d)["pods"] = []any{map[string]any{"podId": "srv-a-0"}}
		}},
		{"pod url empty", func(d map[string]any) {
			serverEntry(d)["pods"] = []any{map[string]any{"podId": "srv-a-0", "url": ""}}
		}},
		{"pod url not a string", func(d map[string]any) {
			serverEntry(d)["pods"] = []any{map[string]any{"podId": "srv-a-0", "url": 8080}}
		}},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			document := routesDocumentValue()
			testCase.mutate(document)
			encoded, err := json.Marshal(document)
			if err != nil {
				t.Fatalf("marshal %s: %v", testCase.name, err)
			}
			legacyErr, receivedErr := shapePathErrors(t, string(encoded))
			if legacyErr == nil {
				t.Errorf("ValidateLegacySnapshot accepted a document with %s", testCase.name)
			}
			if receivedErr == nil {
				t.Errorf("ValidateReceivedSnapshot accepted a document with %s", testCase.name)
			}
		})
	}
}

// TestRoutesDocumentShapeAcceptsRealShapes is the positive half: the shapes real
// snapshots carry must keep validating on both paths, or the tightening would
// cost the Gateway its routing.
//
// The shapes are taken from artefacts in this repository rather than invented:
// apps/gateway-go/testdata/gateway-snapshot-ts-explicit-null.json carries
// `"pods": null` and `"autoscaling": null`, and a Go-built snapshot with no
// published tools has a nil publications map, which marshals as
// `"publications": null` (see apps/gateway-go/data/gateway-routes-lkg.json,
// whose document has no publications member at all).
func TestRoutesDocumentShapeAcceptsRealShapes(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(document map[string]any)
	}{
		{"baseline", func(map[string]any) {}},
		{"pods only, no url", func(d map[string]any) {
			delete(serverEntry(d), "url")
			serverEntry(d)["pods"] = []any{map[string]any{"podId": "srv-a-0", "url": "http://10.0.0.7:8080/mcp"}}
		}},
		{"url and pods together", func(d map[string]any) {
			serverEntry(d)["pods"] = []any{map[string]any{"podId": "srv-a-0", "url": "http://10.0.0.7:8080/mcp"}}
		}},
		{"empty servers", func(d map[string]any) { d["servers"] = map[string]any{} }},
		{"empty grants", func(d map[string]any) { d["grants"] = []any{} }},
		// `publications` is additive: absent is the pre-publications shape.
		{"publications absent", func(d map[string]any) { delete(d, "publications") }},
		// Deliberate difference from isRoutesDocument: a Go nil map marshals as
		// null, so a re-persisted last-known-good snapshot must stay loadable.
		{"publications null", func(d map[string]any) { d["publications"] = nil }},
		// `pods: null` and `autoscaling: null` both appear in the real persisted
		// fixtures; autoscaling is advisory and deliberately not shape-checked.
		{"pods null", func(d map[string]any) { serverEntry(d)["pods"] = nil }},
		{"autoscaling null", func(d map[string]any) { serverEntry(d)["autoscaling"] = nil }},
		{"authentication null", func(d map[string]any) { serverEntry(d)["authentication"] = nil }},
		{"unknown member", func(d map[string]any) { serverEntry(d)["fieldThisGoStructDoesNotKnow"] = map[string]any{"n": 1} }},
		// A claimed mapping or publication the Go struct does not model must not
		// make the document unreadable.
		{"claimMapping with a nested object", func(d map[string]any) {
			d["claimMapping"] = map[string]any{"username": "preferred_username", "department": map[string]any{"source": "x"}}
		}},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			document := routesDocumentValue()
			testCase.mutate(document)
			encoded, err := json.Marshal(document)
			if err != nil {
				t.Fatalf("marshal %s: %v", testCase.name, err)
			}
			legacyErr, receivedErr := shapePathErrors(t, string(encoded))
			if legacyErr != nil {
				t.Errorf("ValidateLegacySnapshot rejected %s: %v", testCase.name, legacyErr)
			}
			if receivedErr != nil {
				t.Errorf("ValidateReceivedSnapshot rejected %s: %v", testCase.name, receivedErr)
			}
		})
	}
}
