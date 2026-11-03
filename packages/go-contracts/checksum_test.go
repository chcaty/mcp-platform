// Package contracts_test holds the cross-language golden tests for the
// Manager <-> Gateway wire contracts.
//
// The fixtures under testdata/ are produced by the *TypeScript* implementation
// (the removed packages/contracts/src/gateway-control.ts, `createGatewaySnapshot`), not by
// hand, so they pin the real wire shape the Console and the Node.js Manager
// emit. The generator command is recorded in testdata/README.md.
package contracts_test

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/mcp-platform/contracts"
)

const (
	goldenFixture = "testdata/gateway-snapshot.json"
	// goldenChecksum is what the TypeScript routesChecksum() computed for the
	// fixture document. It is the whole point of the golden test: the Go
	// implementation must reproduce it byte for byte.
	goldenChecksum = "56310be5c4e86ac4ec6b3f43817c2e3f4cd2a470f2f10c28e1517df34388336a"
)

func readFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(".", goldenFixture))
	if err != nil {
		t.Fatalf("read golden fixture: %v", err)
	}
	return data
}

func parseFixture(t *testing.T) contracts.GatewaySnapshot {
	t.Helper()
	var snapshot contracts.GatewaySnapshot
	if err := json.Unmarshal(readFixture(t), &snapshot); err != nil {
		t.Fatalf("unmarshal golden fixture: %v", err)
	}
	return snapshot
}

func TestReceivedSnapshotRejectsReservedAppProxyNamespace(t *testing.T) {
	t.Parallel()
	snapshot := parseFixture(t)
	for _, entry := range snapshot.Document.Servers {
		snapshot.Document.Servers["_apps"] = entry
		break
	}
	snapshot.RebaseChecksum()
	if err := contracts.ValidateReceivedSnapshot(&snapshot); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("reserved MCP Apps namespace accepted: %v", err)
	}
}

// fixtureAsAny decodes the fixture the way an untyped wire consumer would, so
// the canonical form of the raw bytes can be compared against the canonical
// form of the Go structs.
func fixtureAsAny(t *testing.T) map[string]any {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal(readFixture(t), &value); err != nil {
		t.Fatalf("unmarshal golden fixture as any: %v", err)
	}
	return value
}

// TestGoldenSnapshotEnvelope pins the versioned envelope fields.
func TestGoldenSnapshotEnvelope(t *testing.T) {
	snapshot := parseFixture(t)
	if snapshot.APIVersion != contracts.GatewayControlAPIVersion {
		t.Errorf("apiVersion = %q, want %q", snapshot.APIVersion, contracts.GatewayControlAPIVersion)
	}
	if snapshot.Kind != contracts.GatewaySnapshotKind {
		t.Errorf("kind = %q, want %q", snapshot.Kind, contracts.GatewaySnapshotKind)
	}
	if snapshot.Revision != 42 {
		t.Errorf("revision = %d, want 42", snapshot.Revision)
	}
	if snapshot.ChecksumSHA256 != goldenChecksum {
		t.Errorf("fixture checksumSha256 = %q, want the TS value %q", snapshot.ChecksumSHA256, goldenChecksum)
	}
}

// TestGoldenSnapshotDocumentFields asserts the fixture unmarshals into a fully
// populated RoutesDocument. Every field of every nested struct is spelled out
// (rather than spot-checked) so a dropped or renamed JSON field fails here.
func TestGoldenSnapshotDocumentFields(t *testing.T) {
	five := 5.0
	twoPointFive := 2.5

	want := contracts.RoutesDocument{
		Version:     1,
		GeneratedAt: "2026-01-15T08:30:00.000Z",
		Grants: []contracts.AccessGrant{
			{SubjectType: "authenticated", SubjectID: "*", ServerID: "*", Actions: []string{"discover", "call"}},
			{SubjectType: "group", SubjectID: "platform-eng", ServerID: "weather", Actions: []string{"call", "manage"}},
			{SubjectType: "role", SubjectID: "mcp-admin", ServerID: "github", Actions: []string{"discover"}},
			{SubjectType: "user", SubjectID: "user-123", ServerID: "weather", Actions: []string{"discover", "call"}},
		},
		ClaimMapping: contracts.ClaimMapping{
			Username: "preferred_username",
			Email:    "email",
			TenantID: "tenant_id",
			Groups:   "groups",
			Roles:    "realm_access.roles",
			Department: &contracts.DepartmentClaimMapping{
				Source:      "wecom_department_ids",
				Strategy:    "priority",
				PriorityIDs: []int{7, 3},
				OnNoMatch:   "omit",
			},
		},
		Servers: map[string]contracts.RouteServerEntry{
			"weather": {
				DisplayName: "Weather",
				URL:         "http://weather.mcp.svc.cluster.local:8080",
				Pods: []contracts.RoutePodEntry{
					{PodID: "weather-7d9f-abc", URL: "http://10.0.0.7:8080", Status: "ready"},
					{PodID: "weather-7d9f-def", URL: "http://10.0.0.8:8080", Status: "draining"},
				},
				Transport: "http",
				Expose:    true,
				Headers:   map[string]string{"X-Tenant": "acme"},
				// The fixture carries {"type":"bearer","secretRef":"env:WEATHER_TOKEN"}.
				// contracts.DownstreamAuthentication mirrors the TS wire shape
				// {type, secretRef, header?} field for field.
				Authentication:     &contracts.DownstreamAuthentication{Type: "bearer", SecretRef: "env:WEATHER_TOKEN"},
				CapabilityRevision: "sha256:abc123",
				Autoscaling:        &contracts.AutoscalingInfo{TargetActiveTasksPerReplica: &five},
			},
			"github": {
				DisplayName:        "GitHub MCP",
				URL:                "https://mcp.internal.example/github",
				Transport:          "http",
				Expose:             false,
				Headers:            map[string]string{"X-Trace": "on"},
				Authentication:     &contracts.DownstreamAuthentication{Type: "api-key", SecretRef: "file:/run/secrets/github", Header: "X-API-Key"},
				CapabilityRevision: "sha256:def456",
				Autoscaling:        &contracts.AutoscalingInfo{TargetActiveTasksPerReplica: &twoPointFive},
			},
		},
		Publications: map[string]contracts.RouteToolPublication{
			"weather-plus": {
				DisplayName: "Weather Plus",
				Revision:    3,
				Tools: []contracts.ToolPublicationBinding{{
					ExposedName:      "get_forecast",
					SourceServerID:   "weather",
					SourceToolName:   "forecast",
					Title:            "Forecast",
					Description:      "Seven day forecast",
					DescriptorSHA256: "sha256:111aaa",
					Descriptor: map[string]any{
						"name":        "forecast",
						"description": "Seven day forecast",
						"inputSchema": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"city": map[string]any{"type": "string"},
								"days": map[string]any{"type": "integer"},
							},
							"required": []any{"city"},
						},
						"annotations": map[string]any{"readOnlyHint": true, "maxDays": float64(10)},
					},
				}},
			},
		},
	}

	snapshot := parseFixture(t)
	if !reflect.DeepEqual(snapshot.Document, want) {
		t.Errorf("document did not round-trip field for field\n got: %s\nwant: %s",
			mustJSON(t, snapshot.Document), mustJSON(t, want))
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatalf("marshal for diagnostics: %v", err)
	}
	return string(data)
}

// TestGoldenSnapshotNoSilentFieldDrops is the "no silent drops" guard: the
// canonical form of the re-marshalled Go structs must equal the canonical form
// of the raw fixture bytes exactly.
//
// Any dropped or renamed JSON tag in any nested struct makes this fail, which
// is exactly what a golden test is for. This guard originally had to carve out
// servers.*.authentication.secretRef because DownstreamAuth could not hold it;
// the contract type is now DownstreamAuthentication, so nothing may be carved
// out any more.
//
// It marshals the *document*, not the envelope: GatewaySnapshot keeps a decoded
// document's bytes verbatim (see its MarshalJSON comment) so a snapshot keeps
// verifying across a round trip. Comparing the envelope would therefore always
// succeed and the guard would stop testing the structs.
func TestGoldenSnapshotNoSilentFieldDrops(t *testing.T) {
	snapshot := parseFixture(t)

	fixture := fixtureAsAny(t)
	rawCanonical := contracts.CanonicalJSON(fixture)
	if !strings.Contains(rawCanonical, `"secretRef"`) {
		t.Fatal("fixture unexpectedly carries no secretRef; this guard is no longer testing anything")
	}

	remarshalled, err := json.Marshal(snapshot.Document)
	if err != nil {
		t.Fatalf("re-marshal parsed document: %v", err)
	}
	var goAny map[string]any
	if err := json.Unmarshal(remarshalled, &goAny); err != nil {
		t.Fatalf("unmarshal re-marshalled document: %v", err)
	}

	want := contracts.CanonicalJSON(fixture["document"])
	got := contracts.CanonicalJSON(goAny)
	if got != want {
		t.Errorf("Go structs dropped or renamed a fixture field\n got: %s\nwant: %s", got, want)
	}
	if !strings.Contains(got, `"secretRef"`) {
		t.Error("Go structs dropped servers.*.authentication.secretRef")
	}
}

// TestGoldenSnapshotChecksumMatchesTypeScript is roadmap test priority 1:
// a snapshot generated by the TypeScript Manager must checksum-verify in Go.
//
// It originally failed on a real interop bug: RouteServerEntry.Authentication
// was typed *DownstreamAuth ({type, header, token}) while the TS wire contract
// is DownstreamAuthentication ({type, secretRef, header?}), so Go silently
// dropped secretRef and recomputed a different checksum. The field is now typed
// as DownstreamAuthentication and the TS checksum verifies unchanged; the Go
// Gateway also resolves SecretRef rather than the never-set Token.
//
// The remaining known canonicalisation divergences (localeCompare key order,
// JSON null treated as absent, unknown fields not checksummed) do not affect
// this fixture; they are pinned separately below so they cannot regress
// silently.
func TestGoldenSnapshotChecksumMatchesTypeScript(t *testing.T) {
	snapshot := parseFixture(t)

	got := contracts.RoutesChecksum(&snapshot.Document)
	if got != goldenChecksum {
		t.Errorf("RoutesChecksum = %s, want the TypeScript checksum %s\ncanonical(go) = %s",
			got, goldenChecksum, contracts.CanonicalJSON(snapshot.Document))
	}
	if err := contracts.ValidateSnapshot(&snapshot); err != nil {
		t.Errorf("ValidateSnapshot rejected a TypeScript-produced snapshot: %v", err)
	}
}

// collatingTiedKeyDocument is the key set the collator cannot separate: two
// NFC/NFD pairs, each of whose members UCA weighs identically at every level.
const collatingTiedKeyDocument = `{"é":1,"e\u0301":2,"à":3,"a\u0300":4}`

// TestCollatingTiedKeysProduceOneChecksum pins that a document whose keys tie
// under the collator still has exactly ONE canonical form.
//
// sortStableKeys sorts keys taken from a Go map with an ICU collator to
// reproduce `localeCompare`, and the collator returns 0 for `"é"` and `"e\u0301"`
// (as it does for `"à"`/`"a\u0300"`): a stable sort then keeps whichever of the
// two map iteration happened to yield first, which changes from call to call.
// Measured on this package before the fix, 2000 calls over this document
// produced three distinct checksums (split 1491/272/237). The Manager publishes
// the one it computed, the Gateway recomputes another over the same bytes,
// ValidateSnapshotDocument fails, and the Gateway silently keeps its previous
// revision forever.
//
// TypeScript cannot be reproduced here even in principle: its stable sort leaves
// such a tie in the object's insertion order, which a document received as JSON
// no longer carries. The fix pins a total order — collator first, raw bytes as
// the tie-break — and this test is what keeps that order total.
func TestCollatingTiedKeysProduceOneChecksum(t *testing.T) {
	checksums := make(map[string]int)
	for i := 0; i < 2000; i++ {
		sum, err := contracts.DocumentChecksumJSON(json.RawMessage(collatingTiedKeyDocument))
		if err != nil {
			t.Fatalf("iteration %d: DocumentChecksumJSON: %v", i, err)
		}
		checksums[sum]++
	}
	if len(checksums) != 1 {
		t.Fatalf("2000 checksums of one document produced %d distinct values: %v", len(checksums), checksums)
	}

	// The canonical string is the value the checksum covers, so it has to be one
	// value as well.
	canonical := make(map[string]int)
	for i := 0; i < 2000; i++ {
		var value any
		if err := json.Unmarshal([]byte(collatingTiedKeyDocument), &value); err != nil {
			t.Fatalf("iteration %d: unmarshal: %v", i, err)
		}
		canonical[contracts.CanonicalJSON(value)]++
	}
	if len(canonical) != 1 {
		t.Fatalf("2000 canonical forms of one document produced %d distinct values: %v", len(canonical), canonical)
	}

	// Collation puts the {a\u0300, à} group before the {e\u0301, é} group; inside
	// a group the byte order breaks the tie (61 cc 80 < c3 a0, 65 cc 81 < c3 a9),
	// which is the pinned, reproducible half of what Node leaves to insertion
	// order.
	want := `{"a` + "\u0300" + `":4,"à":3,"e` + "\u0301" + `":2,"é":1}`
	for got := range canonical {
		if got != want {
			t.Errorf("canonical form = %s, want the byte-tie-broken %s", got, want)
		}
	}

	// The one checksum is the checksum of that canonical form.
	if _, err := contracts.DocumentChecksumJSON(json.RawMessage(want)); err != nil {
		t.Fatalf("checksum the canonical form: %v", err)
	}
}

// TestDocumentChecksumJSONRejectsTrailingData pins that the checksum is computed
// over exactly ONE JSON document.
//
// The received-bytes path switched from json.Unmarshal to json.Decoder with
// UseNumber — so a literal outside float64's range canonicalises the way
// JSON.stringify canonicalises it — and Decode ignores everything after the
// first top-level value: before this fix, `{"a":1} trailing` and
// `{"a":1}{"b":2}` both returned a checksum, where json.Unmarshal and
// JavaScript's JSON.parse (which the TypeScript Manager used) reject both.
func TestDocumentChecksumJSONRejectsTrailingData(t *testing.T) {
	base, err := contracts.DocumentChecksumJSON(json.RawMessage(`{"a":1}`))
	if err != nil {
		t.Fatalf("checksum {a:1}: %v", err)
	}

	for _, document := range []string{
		`{"a":1} trailing`,
		`{"a":1}{"b":2}`,
		`{"a":1}]`,
		`{"a":1},`,
		`{"a":1} 0`,
		`null null`,
		`{"a":1`,
	} {
		got, err := contracts.DocumentChecksumJSON(json.RawMessage(document))
		if err == nil {
			t.Errorf("%q was accepted: checksum %s (the checksum of {\"a\":1} is %s)", document, got, base)
		}
	}

	// Trailing whitespace is not data: json.Unmarshal and JSON.parse both accept
	// it, so a document padded with it must keep verifying.
	for _, document := range []string{
		`{"a":1}`,
		`{"a":1} `,
		"\n{\"a\":1}\t\r\n ",
	} {
		got, err := contracts.DocumentChecksumJSON(json.RawMessage(document))
		if err != nil {
			t.Errorf("%q was rejected: %v", document, err)
			continue
		}
		if got != base {
			t.Errorf("%q: checksum = %s, want %s", document, got, base)
		}
	}

	// The checksum of a document with trailing data is not a checksum of the
	// leading value, so a validation built on it cannot be fooled.
	checksum, err := contracts.DocumentChecksumJSON(json.RawMessage(`{"a":1}`))
	if err != nil {
		t.Fatalf("checksum {a:1} again: %v", err)
	}
	if err := contracts.ValidateSnapshotDocument(checksum, json.RawMessage(`{"a":1} trailing`)); err == nil {
		t.Error("ValidateSnapshotDocument accepted a document with trailing data")
	}
}

// TestCanonicalJSONIsKeySortedAndDeterministic pins the canonical form: object
// keys sorted, no whitespace, arrays in order, and the same bytes on every run.
//
// Contract (the removed packages/contracts/src/gateway-control.ts:258-266 stableJson):
// keys are sorted, `undefined` values are skipped, arrays keep their order, and
// a present JSON null stays in the output as `null`.
func TestCanonicalJSONIsKeySortedAndDeterministic(t *testing.T) {
	value := map[string]any{
		"b": float64(2),
		"a": map[string]any{"z": "1", "y": true},
		"c": []any{float64(1), "x"},
		// A present-but-null key must survive: stableJson filters only
		// `undefined`, which JSON cannot express. See
		// TestCanonicalJSONKeepsExplicitNull for why this is an interop contract.
		"d": nil,
	}
	want := `{"a":{"y":true,"z":"1"},"b":2,"c":[1,"x"],"d":null}`
	if got := contracts.CanonicalJSON(value); got != want {
		t.Errorf("CanonicalJSON = %s, want %s", got, want)
	}
	for i := 0; i < 100; i++ {
		if got := contracts.CanonicalJSON(value); got != want {
			t.Fatalf("CanonicalJSON is not deterministic on run %d: %s", i, got)
		}
	}

	// Idempotence: canonicalising the canonical form again is a no-op.
	var reparsed any
	if err := json.Unmarshal([]byte(want), &reparsed); err != nil {
		t.Fatalf("re-parse canonical form: %v", err)
	}
	if got := contracts.CanonicalJSON(reparsed); got != want {
		t.Errorf("CanonicalJSON is not idempotent: %s", got)
	}
}

// TestCanonicalJSONKeepsExplicitNull pins a cross-implementation contract that
// used to be a divergence.
//
// TS filters only `undefined` (gateway-control.ts:261 `entry !== undefined`), so
// an explicit JSON `null` survives into the canonical form:
// stableJson({a:null,b:1}) is `{"a":null,"b":1}`, and an absent key is `{"b":1}`.
// Go's stableJSON skipped nil map values, so it produced `{"b":1}` for both and a
// document with an explicit null — a tool descriptor is the common shape —
// checksummed differently in the two implementations.
func TestCanonicalJSONKeepsExplicitNull(t *testing.T) {
	withNull := contracts.CanonicalJSON(map[string]any{"a": nil, "b": float64(1)})
	withoutNull := contracts.CanonicalJSON(map[string]any{"b": float64(1)})

	if withNull != `{"a":null,"b":1}` {
		t.Errorf("CanonicalJSON(map with null) = %s, want {\"a\":null,\"b\":1}", withNull)
	}
	if withoutNull != `{"b":1}` {
		t.Errorf("CanonicalJSON(map without the key) = %s, want {\"b\":1}", withoutNull)
	}
	if withNull == withoutNull {
		t.Error("an explicit null and an absent key must not canonicalise to the same bytes")
	}
}

// TestCanonicalJSONLeavesHTMLAndLineSeparatorsLiteral pins the byte contract that
// a JSON encoding must not be "HTML-safe" here.
//
// encoding/json escapes `<`, `>`, `&` (and always U+2028/U+2029) so that JSON can
// be embedded in HTML; `JSON.stringify` does not. A document whose URL carries a
// query string (`...?a=1&b=2`) therefore checksummed differently in Go, which
// made a TypeScript-produced snapshot unverifiable by the Go Gateway. Required
// escapes (quote, backslash, control characters) must of course stay.
func TestCanonicalJSONLeavesHTMLAndLineSeparatorsLiteral(t *testing.T) {
	got := contracts.CanonicalJSON(map[string]any{
		"a&b":   float64(1),
		"x":     "a&b<c>d\u2028e\u2029f",
		"lines": "break\n\ttab\r\u0001",
	})
	want := "{\"a&b\":1,\"lines\":\"break\\n\\ttab\\r\\u0001\",\"x\":\"a&b<c>d\u2028e\u2029f\"}"
	if got != want {
		t.Errorf("CanonicalJSON = %q, want %q", got, want)
	}
	for _, escape := range []string{`\u0026`, `\u003c`, `\u003e`, `\u2028`, `\u2029`} {
		if strings.Contains(got, escape) {
			t.Errorf("CanonicalJSON escaped %s, but JSON.stringify leaves it literal: %q", escape, got)
		}
	}
}

// TestReceivedSnapshotIsVerifiedOverTheWireValue pins the rule that a snapshot
// decoded from JSON is verified against the document's received bytes, then
// adopted: from that point on the typed document and the checksum describe each
// other, so a later edit is still caught.
//
// An explicit null and a field RoutesDocument has no field for survive in the
// parsed value and vanish in the struct, so a checksum computed from the struct
// cannot reproduce what the TypeScript Manager published. The
// cross-implementation fixtures in the Gateway module pin the checksum itself;
// this test pins the mechanism so a regression is localised.
func TestReceivedSnapshotIsVerifiedOverTheWireValue(t *testing.T) {
	const raw = `{"apiVersion":"mcp-platform.io/gateway-control/v1","kind":"GatewaySnapshot","revision":1,` +
		`"document":{"version":1,"generatedAt":"2026-01-15T10:30:00.000Z","grants":[],` +
		`"claimMapping":{"username":"preferred_username","email":"email","tenantId":"tenant_id",` +
		`"groups":"groups","roles":"realm_access.roles"},` +
		`"servers":{"weather":{"displayName":"W","transport":"http","expose":true,` +
		`"url":"http://127.0.0.1:1/mcp","autoscaling":null,"unknownField":"kept"}},"publications":{}},` +
		`"checksumSha256":"` + wireChecksum + `"}`

	var snapshot contracts.GatewaySnapshot
	if err := json.Unmarshal([]byte(raw), &snapshot); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	if err := contracts.ValidateReceivedSnapshot(&snapshot); err != nil {
		t.Fatalf("ValidateReceivedSnapshot rejected a snapshot whose checksum covers its bytes: %v", err)
	}

	// The wire value, not the typed struct, is what the received checksum covers.
	typed := contracts.RoutesChecksum(&snapshot.Document)
	if typed == wireChecksum {
		t.Fatalf("typed document reproduces the wire checksum (%s): the fixture no longer carries a null or an unknown field", typed)
	}
	if snapshot.ChecksumSHA256 != typed {
		t.Errorf("checksum after adoption = %s, want the typed checksum %s", snapshot.ChecksumSHA256, typed)
	}
	if err := contracts.ValidateSnapshot(&snapshot); err != nil {
		t.Errorf("an adopted snapshot must validate: %v", err)
	}

	// Adoption is what keeps a later edit detectable, and a re-encode verifiable.
	var tampered contracts.GatewaySnapshot
	if err := json.Unmarshal([]byte(raw), &tampered); err != nil {
		t.Fatalf("unmarshal snapshot again: %v", err)
	}
	if err := contracts.ValidateReceivedSnapshot(&tampered); err != nil {
		t.Fatalf("adopt snapshot for the tamper case: %v", err)
	}
	entry := tampered.Document.Servers["weather"]
	entry.DisplayName = "Tampered"
	tampered.Document.Servers["weather"] = entry
	if err := contracts.ValidateSnapshot(&tampered); err == nil {
		t.Error("an adopted snapshot accepted a changed document")
	}

	encoded, err := json.Marshal(&snapshot)
	if err != nil {
		t.Fatalf("marshal adopted snapshot: %v", err)
	}
	var roundTripped contracts.GatewaySnapshot
	if err := json.Unmarshal(encoded, &roundTripped); err != nil {
		t.Fatalf("unmarshal adopted snapshot: %v", err)
	}
	if err := contracts.ValidateReceivedSnapshot(&roundTripped); err != nil {
		t.Errorf("a re-encoded snapshot no longer verifies: %v", err)
	}
}

// wireChecksum is the checksum of the document embedded in
// TestReceivedSnapshotIsVerifiedOverTheWireValue, produced by the real
// TypeScript routesChecksum over the parsed document (the recovered stableJson
// of packages/contracts/src/gateway-control.ts, run under Node). The fixture's
// server entry carries a `url` because ValidateReceivedSnapshot now applies the
// routes-document shape check; the checksum was re-derived from the same
// TypeScript algorithm over the updated document.
const wireChecksum = "4e4c2f50a223eaa97b9a63e6cc5aca2e90f39bf285dfa1ffad8d7fc1ac6ab54f"

// legacyDocumentJSON is a routes document in the shape the pre-versioning
// TypeScript Manager persisted into its last-known-good file: no apiVersion and
// no kind around it.
//
// The server entry is complete — `transport` and `expose` included — because the
// TypeScript RouteServerEntry declares both as required and isRoutesDocument
// rejects an entry without them: an earlier version of this fixture omitted them,
// which the old, weaker Go check accepted and the TypeScript parseGatewaySnapshot
// never would have.
const legacyDocumentJSON = `{"version":1,"generatedAt":"2026-01-01T00:00:00.000Z",` +
	`"grants":[],"claimMapping":{},` +
	`"servers":{"srv-a":{"displayName":"A","url":"http://127.0.0.1:1/mcp","transport":"http","expose":true}},` +
	`"publications":{}}`

// TestValidateLegacySnapshot pins the three checks `allowLegacy` in the
// TypeScript parseGatewaySnapshot still applied, plus the normalisation it did.
//
// The Go port accepted any object whose revision was positive and whose document
// claimed version 1, so a truncated or edited last-known-good file was adopted
// without its checksum ever being verified — even though the Gateway derives
// routing and authorization from that document.
func TestValidateLegacySnapshot(t *testing.T) {
	checksum, err := contracts.DocumentChecksumJSON(json.RawMessage(legacyDocumentJSON))
	if err != nil {
		t.Fatalf("checksum the legacy document: %v", err)
	}
	decode := func(document, checksum string) contracts.GatewaySnapshot {
		t.Helper()
		raw := fmt.Sprintf(`{"revision":5,"document":%s,"checksumSha256":%q}`, document, checksum)
		var snap contracts.GatewaySnapshot
		if err := json.Unmarshal([]byte(raw), &snap); err != nil {
			t.Fatalf("decode legacy snapshot: %v", err)
		}
		return snap
	}

	snap := decode(legacyDocumentJSON, checksum)
	if err := contracts.ValidateLegacySnapshot(&snap); err != nil {
		t.Fatalf("a matching legacy snapshot was rejected: %v", err)
	}
	// Normalised onto the current envelope, and no longer carrying wire bytes:
	// downstream sees one typed value, as parseGatewaySnapshot produced.
	if snap.APIVersion != contracts.GatewayControlAPIVersion || snap.Kind != contracts.GatewaySnapshotKind {
		t.Errorf("legacy snapshot envelope = %q/%q, want it normalised", snap.APIVersion, snap.Kind)
	}
	if len(snap.WireDocument()) != 0 {
		t.Error("legacy snapshot kept its wire bytes after validation")
	}
	if err := contracts.ValidateSnapshot(&snap); err != nil {
		t.Errorf("the normalised legacy snapshot does not pass the strict check: %v", err)
	}

	// A document whose bytes no longer match the checksum is what the old code
	// adopted: reject it.
	tampered := strings.Replace(legacyDocumentJSON, "http://127.0.0.1:1/mcp", "http://attacker.invalid/mcp", 1)
	if err := contracts.ValidateLegacySnapshot(new(contracts.GatewaySnapshot)); err == nil {
		t.Error("an empty snapshot must not validate as legacy")
	}
	bad := decode(tampered, checksum)
	if err := contracts.ValidateLegacySnapshot(&bad); err == nil {
		t.Error("a legacy snapshot with a stale checksum was accepted")
	}

	// Shape and revision rules. Each document gets its own valid checksum, so
	// the rule under test is the only thing that can reject it.
	for name, document := range map[string]string{
		"document version 2": strings.Replace(legacyDocumentJSON, `"version":1`, `"version":2`, 1),
		"missing grants": `{"version":1,"generatedAt":"2026-01-01T00:00:00.000Z","claimMapping":{},` +
			`"servers":{"srv-a":{"url":"http://127.0.0.1:1/mcp"}},"publications":{}}`,
		"missing servers": `{"version":1,"generatedAt":"2026-01-01T00:00:00.000Z","grants":[],` +
			`"claimMapping":{},"publications":{}}`,
	} {
		sum, err := contracts.DocumentChecksumJSON(json.RawMessage(document))
		if err != nil {
			t.Fatalf("%s: checksum the document: %v", name, err)
		}
		candidate := decode(document, sum)
		if err := contracts.ValidateLegacySnapshot(&candidate); err == nil {
			t.Errorf("%s: legacy snapshot was accepted", name)
		}
	}

	noRevision := decode(legacyDocumentJSON, checksum)
	noRevision.Revision = 0
	if err := contracts.ValidateLegacySnapshot(&noRevision); err == nil {
		t.Error("a legacy snapshot without a positive revision was accepted")
	}
}

// TestCanonicalJSONKeyOrderMatchesTypeScript asserts the canonical key order
// is the TypeScript one: `localeCompare`
// (the removed packages/contracts/src/gateway-control.ts:262) is a UCA/ICU comparison, not
// a code-point comparison.
//
// For headers {"X-Tenant":"acme","authorization":"b"} TypeScript emits
// `authorization` first ("authorization" < "X-Tenant" at the primary level,
// because 'a' < 'x'), while plain byte order would emit `X-Tenant` first
// ('X' 0x58 < 'a' 0x61). checksum.go therefore sorts with
// golang.org/x/text/collate, and this test pins the ordering that TypeScript
// actually produces so the two implementations cannot drift again.
func TestCanonicalJSONKeyOrderMatchesTypeScript(t *testing.T) {
	got := contracts.CanonicalJSON(map[string]any{"X-Tenant": "acme", "authorization": "b"})
	want := `{"authorization":"b","X-Tenant":"acme"}`
	if got != want {
		t.Errorf("CanonicalJSON = %s, want localeCompare-sorted %s", got, want)
	}

	// Punctuation and digits also follow UCA, not code points: "_" < "-" < "1".
	got = contracts.CanonicalJSON(map[string]any{"a1": 1, "a-1": 1, "a_1": 1})
	want = `{"a_1":1,"a-1":1,"a1":1}`
	if got != want {
		t.Errorf("CanonicalJSON = %s, want localeCompare-sorted %s", got, want)
	}

	// Tertiary (case) tie-break: lowercase before uppercase.
	got = contracts.CanonicalJSON(map[string]any{"AB": 1, "Ab": 1, "aB": 1, "ab": 1})
	want = `{"ab":1,"aB":1,"Ab":1,"AB":1}`
	if got != want {
		t.Errorf("CanonicalJSON = %s, want localeCompare-sorted %s", got, want)
	}
}

// TestRoutesChecksumIsKeyOrderInsensitive builds the fixture's document from a
// key-reordered encoding: Go's json.Marshal emits map keys alphabetically, so
// the resulting JSON text has a different key order than the TS fixture.
//
// Finding (matches the API contract): object key ORDER is not part of the
// checksum — stableJson sorts keys — so the checksum must be unchanged.
// Array order IS significant (stableJson does not sort arrays), so reordering
// grants must change the checksum.
func TestRoutesChecksumIsKeyOrderInsensitive(t *testing.T) {
	snapshot := parseFixture(t)
	baseline := contracts.RoutesChecksum(&snapshot.Document)

	// Re-encode the document with a different key order.
	reorderedBytes, err := json.Marshal(fixtureAsAny(t)["document"])
	if err != nil {
		t.Fatalf("re-marshal document: %v", err)
	}
	var reordered contracts.RoutesDocument
	if err := json.Unmarshal(reorderedBytes, &reordered); err != nil {
		t.Fatalf("unmarshal reordered document: %v", err)
	}
	if got := contracts.RoutesChecksum(&reordered); got != baseline {
		t.Errorf("reordered keys changed the checksum: %s != %s", got, baseline)
	}

	// Same document, same value: the checksum is stable across runs.
	for i := 0; i < 5; i++ {
		if got := contracts.RoutesChecksum(&reordered); got != baseline {
			t.Fatalf("checksum is not deterministic on run %d: %s != %s", i, got, baseline)
		}
	}

	// One changed value: a different checksum. A fresh parse avoids aliasing the
	// maps of the value compared above.
	valueChanged := parseFixture(t).Document
	entry := valueChanged.Servers["weather"]
	entry.Expose = false
	valueChanged.Servers["weather"] = entry
	if got := contracts.RoutesChecksum(&valueChanged); got == baseline {
		t.Error("changing expose from true to false must change the checksum")
	}

	// Reordered array: a different checksum, because arrays are ordered.
	arrayChanged := parseFixture(t).Document
	grants := arrayChanged.Grants
	arrayChanged.Grants = []contracts.AccessGrant{grants[1], grants[0], grants[2], grants[3]}
	if got := contracts.RoutesChecksum(&arrayChanged); got == baseline {
		t.Error("reordering grants must change the checksum (arrays are order-significant)")
	}
}

// TestReMarshalReproducesCanonicalForm: parsing the fixture, re-marshalling it
// and parsing again must reproduce the same canonical form and the same
// checksum. (Both sides are the Go view of the document, so the known
// secretRef loss cancels out and this property is testable today.)
func TestReMarshalReproducesCanonicalForm(t *testing.T) {
	snapshot := parseFixture(t)
	first := contracts.CanonicalJSON(snapshot.Document)
	firstChecksum := contracts.RoutesChecksum(&snapshot.Document)

	remarshalled, err := json.Marshal(&snapshot)
	if err != nil {
		t.Fatalf("re-marshal snapshot: %v", err)
	}
	var roundTripped contracts.GatewaySnapshot
	if err := json.Unmarshal(remarshalled, &roundTripped); err != nil {
		t.Fatalf("unmarshal round-tripped snapshot: %v", err)
	}
	if got := contracts.CanonicalJSON(roundTripped.Document); got != first {
		t.Errorf("re-marshalling changed the canonical form\n got: %s\nwant: %s", got, first)
	}
	if got := contracts.RoutesChecksum(&roundTripped.Document); got != firstChecksum {
		t.Errorf("re-marshalling changed the checksum: %s != %s", got, firstChecksum)
	}
	if !reflect.DeepEqual(roundTripped.Document, snapshot.Document) {
		t.Error("re-marshalling changed the document value")
	}
}

// TestValidateSnapshotRejectsTamperedEnvelopes covers the negative cases of the
// envelope check: version, kind, revision and checksum are all enforced.
func TestValidateSnapshotRejectsTamperedEnvelopes(t *testing.T) {
	base := parseFixture(t)
	// Make the envelope self-consistent with the Go checksum so this test covers
	// envelope validation only; whether Go reproduces the *TypeScript* checksum is
	// TestGoldenSnapshotChecksumMatchesTypeScript's job.
	base.ChecksumSHA256 = contracts.RoutesChecksum(&base.Document)
	if err := contracts.ValidateSnapshot(&base); err != nil {
		t.Fatalf("a self-consistent snapshot must validate: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*contracts.GatewaySnapshot)
	}{
		{"wrong apiVersion", func(s *contracts.GatewaySnapshot) { s.APIVersion = "mcp-platform.io/gateway-control/v2" }},
		{"empty apiVersion (legacy record)", func(s *contracts.GatewaySnapshot) { s.APIVersion = "" }},
		{"wrong kind", func(s *contracts.GatewaySnapshot) { s.Kind = "RoutesDocument" }},
		{"zero revision", func(s *contracts.GatewaySnapshot) { s.Revision = 0 }},
		{"negative revision", func(s *contracts.GatewaySnapshot) { s.Revision = -1 }},
		{"tampered checksum", func(s *contracts.GatewaySnapshot) { s.ChecksumSHA256 = strings.Repeat("0", 64) }},
		{"tampered document", func(s *contracts.GatewaySnapshot) {
			entry := s.Document.Servers["weather"]
			entry.Expose = false
			s.Document.Servers["weather"] = entry
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			snapshot := base
			testCase.mutate(&snapshot)
			if err := contracts.ValidateSnapshot(&snapshot); err == nil {
				t.Errorf("ValidateSnapshot accepted a tampered envelope (%s)", testCase.name)
			}
		})
	}
}

// TestRoutesChecksumIsConcurrencySafe guards the collate.Collator pooling.
//
// collate.Collator is not safe for concurrent use — it reuses an internal
// iterator — and a single shared instance panicked with
// "index out of range in collate.iter.nextPrimary" as soon as two goroutines
// computed checksums at once (the Gateway validates snapshots from its own
// control-client goroutine). This test hammers the canonicaliser from many
// goroutines; it fails loudly (panic) rather than silently returning a wrong
// checksum if the collators are ever shared again.
func TestRoutesChecksumIsConcurrencySafe(t *testing.T) {
	// Mixed-case and punctuated keys force the collation path on every call.
	value := map[string]any{
		"X-Tenant":      "acme",
		"authorization": "b",
		"a_1":           "1",
		"a-1":           "2",
		"a1":            "3",
		"Zed":           "z",
		"x-lower":       "q",
	}
	want := contracts.CanonicalJSON(value)

	const goroutines = 32
	const iterations = 200
	var wait sync.WaitGroup
	start := make(chan struct{})
	for g := 0; g < goroutines; g++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			for i := 0; i < iterations; i++ {
				if got := contracts.CanonicalJSON(value); got != want {
					t.Errorf("racy canonicalisation:\n got: %s\nwant: %s", got, want)
					return
				}
			}
		}()
	}
	close(start)
	wait.Wait()
}

// TestCanonicalJSONMatchesJSONStringifyOnNonFiniteNumbers pins the two number
// shapes where encoding/json disagreed with `JSON.stringify`.
//
// Negative zero was written as `-0` (JavaScript writes `0`), and NaN/±Inf were
// refused outright where JavaScript writes `null`, since it has no literal for
// them. Either difference makes a Go checksum unverifiable against a TypeScript
// one for the same document.
func TestCanonicalJSONMatchesJSONStringifyOnNonFiniteNumbers(t *testing.T) {
	cases := []struct {
		name  string
		value any
		want  string
	}{
		{"negative zero", map[string]any{"n": math.Copysign(0, -1)}, `{"n":0}`},
		{"positive zero", map[string]any{"n": 0.0}, `{"n":0}`},
		{"NaN", map[string]any{"n": math.NaN()}, `{"n":null}`},
		{"positive infinity", map[string]any{"n": math.Inf(1)}, `{"n":null}`},
		{"negative infinity", map[string]any{"n": math.Inf(-1)}, `{"n":null}`},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := contracts.CanonicalJSON(testCase.value); got != testCase.want {
				t.Fatalf("CanonicalJSON = %s, want %s", got, testCase.want)
			}
		})
	}
}

// TestRoutesChecksumDoesNotCollapseOnNonFiniteNumbers pins the failure mode where
// a single non-finite field made the whole document checksum identically to a
// null document: encoding/json refused the struct and stableJSON returned
// "null", so two different documents shared one checksum.
//
// Only the offending field becomes null, which is what JSON.stringify writes;
// the rest of the document still contributes.
func TestRoutesChecksumDoesNotCollapseOnNonFiniteNumbers(t *testing.T) {
	notANumber := math.NaN()
	document := &contracts.RoutesDocument{
		Version:     1,
		GeneratedAt: "2026-01-15T08:30:00.000Z",
		Servers: map[string]contracts.RouteServerEntry{
			"mcp-a": {
				DisplayName: "A",
				Transport:   "http",
				Autoscaling: &contracts.AutoscalingInfo{TargetActiveTasksPerReplica: &notANumber},
			},
		},
	}

	if got, null := contracts.RoutesChecksum(document), contracts.RoutesChecksum(nil); got == null {
		t.Fatalf("a document containing NaN checksummed identically to a null document (%s)", got)
	}

	canonical := contracts.CanonicalJSON(*document)
	if !strings.Contains(canonical, `"targetActiveTasksPerReplica":null`) {
		t.Errorf("a non-finite number was not encoded as null: %s", canonical)
	}
	if !strings.Contains(canonical, `"displayName":"A"`) {
		t.Errorf("the rest of the document was dropped: %s", canonical)
	}
	if !strings.Contains(canonical, `"version":1`) {
		t.Errorf("the rest of the document was dropped: %s", canonical)
	}
}

// TestDocumentChecksumJSONHandlesNumbersOutsideFloat64Range pins the checksum of
// a document holding a numeric literal JavaScript cannot represent.
//
// `JSON.parse("1e400")` yields Infinity and `JSON.stringify` writes that as null,
// so the TypeScript Manager can produce (and verify) such a document. Decoding
// straight into a float64 refused the literal and failed the whole snapshot —
// the Gateway then kept its previous revision for a checksum the other side
// considered valid.
func TestDocumentChecksumJSONHandlesNumbersOutsideFloat64Range(t *testing.T) {
	for name, document := range map[string]string{
		"out of range":          `{"a":1e400}`,
		"negative out of range": `{"a":-1e400}`,
	} {
		got, err := contracts.DocumentChecksumJSON(json.RawMessage(document))
		if err != nil {
			t.Fatalf("%s: DocumentChecksumJSON returned an error: %v", name, err)
		}
		want, err := contracts.DocumentChecksumJSON(json.RawMessage(`{"a":null}`))
		if err != nil {
			t.Fatalf("%s: checksum the null document: %v", name, err)
		}
		if got != want {
			t.Errorf("%s: checksum = %s, want the JSON.stringify value null (%s)", name, got, want)
		}
	}
}

// TestDocumentChecksumJSONNormalisesNumberSpelling pins that decoding with
// json.Number did not change how ordinary numbers are canonicalised: JavaScript
// has one number type, so 1.0, 1 and 1e0 are the same value and one checksum.
func TestDocumentChecksumJSONNormalisesNumberSpelling(t *testing.T) {
	base, err := contracts.DocumentChecksumJSON(json.RawMessage(`{"a":1}`))
	if err != nil {
		t.Fatalf("checksum {a:1}: %v", err)
	}
	for _, document := range []string{`{"a":1.0}`, `{"a":1e0}`, `{"a":1.0000000000000002e0}`} {
		got, err := contracts.DocumentChecksumJSON(json.RawMessage(document))
		if err != nil {
			t.Fatalf("checksum %s: %v", document, err)
		}
		if document == `{"a":1.0000000000000002e0}` {
			// The next float64 up is a different value and must not collapse.
			if got == base {
				t.Errorf("%s checksummed identically to 1", document)
			}
			continue
		}
		if got != base {
			t.Errorf("%s checksum = %s, want the same as {\"a\":1} (%s)", document, got, base)
		}
	}
}

// TestCanonicalJSONKeyOrderIsLocaleIndependent documents the registered residual
// difference around localeCompare (docs/archive/go-rewrite-roadmap.md §7).
//
// Node's localeCompare reads the runtime default locale; Go pins ICU root
// collation (language.Und), which is what the platform's images use. Measured
// under LANG=zh_CN.UTF-8, node sorts ["中","日"] as 日,中 while root collation
// keeps the code-point order asserted here. The point of this test is to make
// that pin explicit: changing it silently would break checksum equality for the
// default locale, which is the case that matters in production.
func TestCanonicalJSONKeyOrderIsLocaleIndependent(t *testing.T) {
	got := contracts.CanonicalJSON(map[string]any{"中": 1, "日": 1})
	if got != `{"中":1,"日":1}` {
		t.Errorf("CanonicalJSON = %s, want root-collation order (中 before 日)", got)
	}
}
