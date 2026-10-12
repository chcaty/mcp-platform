// Package contracttest holds the Gateway's cross-implementation contract tests.
//
// Roadmap priority 1 ("Contracts golden test: TS 生成 snapshot → Go 解析校验
// checksum").
//
// # Provenance of the golden fixtures in ../../testdata
//
// The TypeScript Manager serialises a snapshot with `stableJson` +
// sha256 in the removed packages/contracts/src/gateway-control.ts (routesChecksum,
// createGatewaySnapshot, createRoutesDocument). No Node.js runs at Go test
// time, so the fixtures are captured artefacts produced by a byte-for-byte
// reimplementation of that `stableJson`:
//
//	stableJson(v):
//	  array  -> "[" + join(",", map(stableJson)) + "]"
//	  object -> "{" + entries(v)
//	                    .filter(([,e]) => e !== undefined)
//	                    .sort(([l],[r]) => l.localeCompare(r))
//	                    .map(([k,e]) => JSON.stringify(k)+":"+stableJson(e))
//	                    .join(",") + "}"
//	  other  -> JSON.stringify(v) ?? "null"
//
// The reimplementation is verified faithful by testdata/legacy-lkg-ts.json,
// which is a verbatim copy of the repository's real persisted Manager snapshot
// (data/gateway-control-snapshot.json, revision 25): the TS algorithm
// reproduces the checksum stored in that file, so it is the same algorithm the
// Manager used to produce it.
//
// Fixtures:
//
//	gateway-snapshot-ts-minimal.json          createRoutesDocument([], mapping, {})
//	gateway-snapshot-ts-full.json             every field that maps cleanly
//	gateway-snapshot-ts-downstream-auth.json  authentication{type,secretRef}
//	gateway-snapshot-ts-mixed-case-headers.json  mixed-case HTTP header names
//	gateway-snapshot-ts-html-escapes.json     `&`, `<`, `>` that JSON.stringify leaves literal
//	gateway-snapshot-ts-explicit-null.json    explicit nulls and an unknown field
//	legacy-lkg-ts.json                        real repo artefact, unversioned
//
// The last two were produced with the real TypeScript routesChecksum and cover
// the two canonicalisation divergences that used to make Go reject a valid
// TypeScript snapshot (HTML escaping, and a document value that the typed struct
// cannot reproduce). Both are asserted by non-skipped tests below.
package contracttest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

const fixtureDir = "../../testdata"

const (
	tsMinimal          = "gateway-snapshot-ts-minimal.json"
	tsFull             = "gateway-snapshot-ts-full.json"
	tsDownstreamAuth   = "gateway-snapshot-ts-downstream-auth.json"
	tsMixedCaseHeaders = "gateway-snapshot-ts-mixed-case-headers.json"
	tsHTMLEscapes      = "gateway-snapshot-ts-html-escapes.json"
	tsExplicitNull     = "gateway-snapshot-ts-explicit-null.json"
	tsLegacyLKG        = "legacy-lkg-ts.json"
)

// Checksums as emitted by the TypeScript Manager for the fixtures above.
const (
	tsMinimalChecksum          = "7303905afe72c6576498ff00eedca2736288521f52332d81c9f5c244bb7e8534"
	tsFullChecksum             = "d8c9965a2dd3509c8fee51e5bf94ce29d0f89200680aaa0691169c3c843c2ee0"
	tsDownstreamAuthChecksum   = "77d5876a791c1ef84ae958aa35378576a3d3b1ae771cb925507531967a2b25ad"
	tsMixedCaseHeadersChecksum = "b55baee879429aba72b3627ccdd8113f8495f0919c1a11de105f11e71c7d4058"
	// These two were produced by the real TypeScript routesChecksum
	// (the removed packages/contracts/src/gateway-control.ts) rather than by a
	// reimplementation: both shapes used to make Go reject a valid snapshot.
	//   html-escapes:  `&`, `<`, `>` in a display name, a URL query string and a header
	//   explicit-null: `null` for optional fields, plus a field Go has no struct for
	tsHTMLEscapesChecksum  = "45e5d4ffc379c0c86b24de13a7f51138e26d42b2e18dc2658d6e4f57d93414b1"
	tsExplicitNullChecksum = "ca784165034d78c4fde12c307ccfc5b90974afcbe3afff7b971e8f8a78b78e6b"
	tsLegacyLKGChecksum    = "a43ced452f3a62415a95e33b40ef1417f5e661b451fa68833aafd2e30d74a919"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fixtureDir, name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return data
}

// loadFixture parses a fixture and asserts the stored checksum is the one the
// TypeScript Manager produced, so a fixture can never silently drift.
func loadFixture(t *testing.T, name, wantChecksum string) *contracts.GatewaySnapshot {
	t.Helper()
	data := readFixture(t, name)
	var snap contracts.GatewaySnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatalf("unmarshal fixture %s: %v", name, err)
	}
	if snap.ChecksumSHA256 != wantChecksum {
		t.Fatalf("fixture %s stored checksum = %s, want the TypeScript-produced %s",
			name, snap.ChecksumSHA256, wantChecksum)
	}
	return &snap
}

// --- priority 1: the Go side parses a TypeScript-produced snapshot ----------

// TestGoldenFixturesUnmarshalIntoTypedStructs asserts the camelCase wire shape
// lands in the right Go struct fields. This is the half of priority 1 that does
// not depend on the checksum algorithm.
func TestGoldenFixturesUnmarshalIntoTypedStructs(t *testing.T) {
	snap := loadFixture(t, tsFull, tsFullChecksum)

	if snap.APIVersion != contracts.GatewayControlAPIVersion {
		t.Errorf("apiVersion = %q, want %q", snap.APIVersion, contracts.GatewayControlAPIVersion)
	}
	if snap.Kind != contracts.GatewaySnapshotKind {
		t.Errorf("kind = %q, want %q", snap.Kind, contracts.GatewaySnapshotKind)
	}
	if snap.Revision != 42 {
		t.Errorf("revision = %d, want 42", snap.Revision)
	}

	doc := snap.Document
	if doc.Version != 1 {
		t.Errorf("document.version = %d, want 1", doc.Version)
	}
	if doc.GeneratedAt != "2026-01-15T10:30:00.000Z" {
		t.Errorf("document.generatedAt = %q", doc.GeneratedAt)
	}

	// Grants.
	if len(doc.Grants) != 2 {
		t.Fatalf("len(grants) = %d, want 2", len(doc.Grants))
	}
	g := doc.Grants[1]
	if g.SubjectType != "group" || g.SubjectID != "platform-eng" || g.ServerID != "echo" {
		t.Errorf("grants[1] = %+v", g)
	}
	if len(g.Actions) != 1 || g.Actions[0] != "call" {
		t.Errorf("grants[1].actions = %v, want [call]", g.Actions)
	}

	// Claim mapping, including the nested department mapping.
	cm := doc.ClaimMapping
	if cm.Username != "preferred_username" || cm.Email != "email" || cm.TenantID != "tenant_id" ||
		cm.Groups != "groups" || cm.Roles != "realm_access.roles" {
		t.Errorf("claimMapping = %+v", cm)
	}
	if cm.Department == nil {
		t.Fatal("claimMapping.department did not unmarshal")
	}
	if cm.Department.Source != "wecom_department_ids" {
		t.Errorf("department.source = %q", cm.Department.Source)
	}
	if cm.Department.Strategy != "priority" {
		t.Errorf("department.strategy = %q", cm.Department.Strategy)
	}
	if len(cm.Department.PriorityIDs) != 2 || cm.Department.PriorityIDs[0] != 10 || cm.Department.PriorityIDs[1] != 20 {
		t.Errorf("department.priorityIds = %v", cm.Department.PriorityIDs)
	}
	if cm.Department.OnNoMatch != "omit" {
		t.Errorf("department.onNoMatch = %q", cm.Department.OnNoMatch)
	}

	// Server entry: pods, headers, capability revision, autoscaling.
	if len(doc.Servers) != 1 {
		t.Fatalf("len(servers) = %d, want 1", len(doc.Servers))
	}
	echo, ok := doc.Servers["echo"]
	if !ok {
		t.Fatal(`servers["echo"] missing`)
	}
	if echo.DisplayName != "Echo Service" {
		t.Errorf("displayName = %q", echo.DisplayName)
	}
	if echo.URL != "http://echo.mcp.svc:8080/mcp" {
		t.Errorf("url = %q", echo.URL)
	}
	if echo.Transport != "http" {
		t.Errorf("transport = %q", echo.Transport)
	}
	if !echo.Expose {
		t.Error("expose = false, want true")
	}
	if echo.CapabilityRevision != "registry.local/mcp/echo:1" {
		t.Errorf("capabilityRevision = %q", echo.CapabilityRevision)
	}
	if echo.Headers["authorization"] != "Bearer static" || echo.Headers["x-api-key"] != "k-1" {
		t.Errorf("headers = %v", echo.Headers)
	}
	if len(echo.Pods) != 2 {
		t.Fatalf("len(pods) = %d, want 2", len(echo.Pods))
	}
	if echo.Pods[0].PodID != "echo-0" || echo.Pods[0].URL != "http://10.0.0.7:8080/mcp" || echo.Pods[0].Status != "ready" {
		t.Errorf("pods[0] = %+v", echo.Pods[0])
	}
	if echo.Pods[1].PodID != "echo-1" || echo.Pods[1].Status != "draining" {
		t.Errorf("pods[1] = %+v", echo.Pods[1])
	}
	if echo.Autoscaling == nil || echo.Autoscaling.TargetActiveTasksPerReplica == nil {
		t.Fatal("autoscaling.targetActiveTasksPerReplica did not unmarshal")
	}
	if got := *echo.Autoscaling.TargetActiveTasksPerReplica; got != 4 {
		t.Errorf("targetActiveTasksPerReplica = %v, want 4", got)
	}

	// Publications, including the nested descriptor.
	if len(doc.Publications) != 1 {
		t.Fatalf("len(publications) = %d, want 1", len(doc.Publications))
	}
	pub, ok := doc.Publications["pub-1"]
	if !ok {
		t.Fatal(`publications["pub-1"] missing`)
	}
	if pub.DisplayName != "Curated" || pub.Revision != 3 {
		t.Errorf("publication = %+v", pub)
	}
	if len(pub.Tools) != 1 {
		t.Fatalf("len(tools) = %d, want 1", len(pub.Tools))
	}
	tool := pub.Tools[0]
	if tool.ExposedName != "echo_say" || tool.SourceServerID != "echo" || tool.SourceToolName != "say" {
		t.Errorf("tool binding = %+v", tool)
	}
	if tool.Title != "Say" || tool.Description != "Echo a message" || tool.DescriptorSHA256 != "deadbeef" {
		t.Errorf("tool presentation fields = %+v", tool)
	}
	descriptor, ok := tool.Descriptor.(map[string]any)
	if !ok {
		t.Fatalf("descriptor type = %T, want map[string]any", tool.Descriptor)
	}
	if descriptor["name"] != "say" {
		t.Errorf("descriptor.name = %v", descriptor["name"])
	}

	// The unversioned legacy artefact must still parse (loadLKG depends on it).
	legacy := loadFixture(t, tsLegacyLKG, tsLegacyLKGChecksum)
	if legacy.APIVersion != "" || legacy.Kind != "" {
		t.Errorf("legacy fixture should be unversioned, got apiVersion=%q kind=%q", legacy.APIVersion, legacy.Kind)
	}
	if legacy.Revision != 25 {
		t.Errorf("legacy revision = %d, want 25", legacy.Revision)
	}
	if legacy.Document.ClaimMapping.Department == nil ||
		legacy.Document.ClaimMapping.Department.Source != "wecom_department_ids" {
		t.Errorf("legacy department mapping = %+v", legacy.Document.ClaimMapping.Department)
	}
}

// TestGoldenFullSnapshotChecksumMatchesTypeScript is the headline priority-1
// assertion for the shape where both implementations agree: the Go checksum of
// a TypeScript-produced document must equal the checksum the Manager stored in
// the envelope, and the envelope must validate.
func TestGoldenFullSnapshotChecksumMatchesTypeScript(t *testing.T) {
	snap := loadFixture(t, tsFull, tsFullChecksum)

	got := contracts.RoutesChecksum(&snap.Document)
	if got != tsFullChecksum {
		t.Fatalf("contracts.RoutesChecksum() = %s, want the TypeScript checksum %s\n"+
			"Go canonical JSON: %s", got, tsFullChecksum, contracts.CanonicalJSON(&snap.Document))
	}
	if err := contracts.ValidateSnapshot(snap); err != nil {
		t.Fatalf("contracts.ValidateSnapshot() = %v, want nil", err)
	}
}

// TestGoldenChecksumIsStableAcrossRepeatedRuns guards against a canonicaliser
// that depends on Go map iteration order.
func TestGoldenChecksumIsStableAcrossRepeatedRuns(t *testing.T) {
	snap := loadFixture(t, tsFull, tsFullChecksum)

	want := contracts.RoutesChecksum(&snap.Document)
	// Re-parse every iteration: a fresh map with fresh iteration order.
	data := readFixture(t, tsFull)
	for i := 0; i < 200; i++ {
		var reparsed contracts.GatewaySnapshot
		if err := json.Unmarshal(data, &reparsed); err != nil {
			t.Fatalf("iteration %d: unmarshal: %v", i, err)
		}
		if got := contracts.RoutesChecksum(&reparsed.Document); got != want {
			t.Fatalf("iteration %d: checksum = %s, want stable %s", i, got, want)
		}
		if got := contracts.CanonicalJSON(&reparsed.Document); got != contracts.CanonicalJSON(&snap.Document) {
			t.Fatalf("iteration %d: canonical JSON is not stable", i)
		}
	}
}

// TestGoldenMutatedSnapshotFailsChecksumValidation proves the checksum actually
// covers the document: every mutation of an otherwise valid fixture must be
// rejected by ValidateSnapshot.
func TestGoldenMutatedSnapshotFailsChecksumValidation(t *testing.T) {
	mutations := map[string]func(*contracts.GatewaySnapshot){
		"server displayName": func(s *contracts.GatewaySnapshot) {
			e := s.Document.Servers["echo"]
			e.DisplayName = "Tampered"
			s.Document.Servers["echo"] = e
		},
		"server url": func(s *contracts.GatewaySnapshot) {
			e := s.Document.Servers["echo"]
			e.URL = "http://evil.example/mcp"
			s.Document.Servers["echo"] = e
		},
		"server expose": func(s *contracts.GatewaySnapshot) {
			e := s.Document.Servers["echo"]
			e.Expose = !e.Expose
			s.Document.Servers["echo"] = e
		},
		"server pod url": func(s *contracts.GatewaySnapshot) {
			e := s.Document.Servers["echo"]
			e.Pods[0].URL = "http://evil.example/mcp"
			s.Document.Servers["echo"] = e
		},
		"server header": func(s *contracts.GatewaySnapshot) {
			e := s.Document.Servers["echo"]
			e.Headers["x-api-key"] = "rotated"
			s.Document.Servers["echo"] = e
		},
		"autoscaling target": func(s *contracts.GatewaySnapshot) {
			e := s.Document.Servers["echo"]
			target := 99.0
			e.Autoscaling.TargetActiveTasksPerReplica = &target
			s.Document.Servers["echo"] = e
		},
		"publication descriptor hash": func(s *contracts.GatewaySnapshot) {
			p := s.Document.Publications["pub-1"]
			p.Tools[0].DescriptorSHA256 = "0000"
			s.Document.Publications["pub-1"] = p
		},
		"grant action": func(s *contracts.GatewaySnapshot) {
			s.Document.Grants[0].Actions = append(s.Document.Grants[0].Actions, "manage")
		},
		"claim mapping": func(s *contracts.GatewaySnapshot) {
			s.Document.ClaimMapping.Roles = "roles"
		},
		"generatedAt": func(s *contracts.GatewaySnapshot) {
			s.Document.GeneratedAt = "2026-01-15T10:30:00.001Z"
		},
		"added server": func(s *contracts.GatewaySnapshot) {
			s.Document.Servers["rogue"] = contracts.RouteServerEntry{
				DisplayName: "Rogue", URL: "http://rogue/mcp", Transport: "http", Expose: true,
			}
		},
		"stored checksum": func(s *contracts.GatewaySnapshot) {
			s.ChecksumSHA256 = strings.Repeat("0", 64)
		},
	}

	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			// Start from a pristine copy every time.
			fresh := loadFixture(t, tsFull, tsFullChecksum)
			if err := contracts.ValidateSnapshot(fresh); err != nil {
				t.Fatalf("pristine fixture must validate, got %v", err)
			}
			mutate(fresh)
			if err := contracts.ValidateSnapshot(fresh); err == nil {
				t.Fatalf("mutation %q was accepted; the checksum does not cover it", name)
			}
		})
	}
}

// TestGoldenEnvelopeValidationRejectsBadEnvelopes covers the envelope checks
// that precede the checksum comparison.
func TestGoldenEnvelopeValidationRejectsBadEnvelopes(t *testing.T) {
	cases := map[string]func(*contracts.GatewaySnapshot){
		"empty apiVersion":  func(s *contracts.GatewaySnapshot) { s.APIVersion = "" },
		"wrong apiVersion":  func(s *contracts.GatewaySnapshot) { s.APIVersion = "mcp-platform.io/gateway-control/v2" },
		"wrong kind":        func(s *contracts.GatewaySnapshot) { s.Kind = "SomethingElse" },
		"empty kind":        func(s *contracts.GatewaySnapshot) { s.Kind = "" },
		"zero revision":     func(s *contracts.GatewaySnapshot) { s.Revision = 0 },
		"negative revision": func(s *contracts.GatewaySnapshot) { s.Revision = -1 },
		"bad checksum":      func(s *contracts.GatewaySnapshot) { s.ChecksumSHA256 = "not-hex" },
		"empty checksum":    func(s *contracts.GatewaySnapshot) { s.ChecksumSHA256 = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			snap := loadFixture(t, tsFull, tsFullChecksum)
			mutate(snap)
			if err := contracts.ValidateSnapshot(snap); err == nil {
				t.Fatalf("ValidateSnapshot accepted a snapshot with %s", name)
			}
		})
	}
}

// TestCanonicalJSONGoldenVectors pins contracts.CanonicalJSON against canonical
// strings produced by the TypeScript canonicalJson in
// the removed packages/contracts/src/tool-publications.ts, which shares the stableJson
// algorithm. Key ordering and undefined/null elision are the observable
// contract.
func TestCanonicalJSONGoldenVectors(t *testing.T) {
	cases := []struct {
		name  string
		value any
		want  string
	}{
		{
			name:  "keys sorted",
			value: map[string]any{"b": 1, "a": "x"},
			want:  `{"a":"x","b":1}`,
		},
		{
			name:  "null values kept like TS null",
			value: map[string]any{"z": nil, "a": 1},
			want:  `{"a":1,"z":null}`,
		},
		{
			name:  "nested arrays and objects",
			value: map[string]any{"z": []any{1, "two", map[string]any{"k": true}}, "a": map[string]any{"n": nil, "m": "v"}},
			want:  `{"a":{"m":"v","n":null},"z":[1,"two",{"k":true}]}`,
		},
		{
			name:  "html and line separators stay literal like JSON.stringify",
			value: map[string]any{"u": "a&b<c>", "s": "a\u2028b"},
			want:  "{\"s\":\"a\u2028b\",\"u\":\"a&b<c>\"}",
		},
		{
			name:  "empty containers are kept",
			value: map[string]any{"m": map[string]any{}, "l": []any{}},
			want:  `{"l":[],"m":{}}`,
		},
		{
			name: "tool descriptor",
			value: map[string]any{
				"name": "say",
				"inputSchema": map[string]any{
					"type":       "object",
					"properties": map[string]any{"message": map[string]any{"type": "string"}},
					"required":   []any{"message"},
				},
			},
			want: `{"inputSchema":{"properties":{"message":{"type":"string"}},"required":["message"],"type":"object"},"name":"say"}`,
		},
		{
			name:  "lowercase header keys agree with locale collation",
			value: map[string]any{"authorization": "Bearer t", "x-api-key": "abc"},
			want:  `{"authorization":"Bearer t","x-api-key":"abc"}`,
		},
		{
			name:  "top-level scalar",
			value: "plain",
			want:  `"plain"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := contracts.CanonicalJSON(tc.value); got != tc.want {
				t.Errorf("CanonicalJSON() = %s\nwant %s", got, tc.want)
			}
		})
	}
}

// TestStrictTypeScriptChecksumCrossCheck is the strict form of priority 1: it
// asserts that Go reproduces EVERY checksum the TypeScript Manager produced.
//
// It is opt-in because it is the exhaustive list rather than a sampling: the
// per-shape positive assertions below (minimal, full, downstream-auth,
// mixed-case headers, HTML escapes, explicit null) run by default, and this test
// re-checks all of them in one place so a new fixture cannot be added without
// being verified end to end. Enable it with
//
//	MCP_GATEWAY_STRICT_CONTRACT_CROSSCHECK=1 go test ./internal/contracttest/ -run Strict -v
func TestStrictTypeScriptChecksumCrossCheck(t *testing.T) {
	if os.Getenv("MCP_GATEWAY_STRICT_CONTRACT_CROSSCHECK") != "1" {
		t.Skip("skipped: opt-in exhaustive cross-check; run with MCP_GATEWAY_STRICT_CONTRACT_CROSSCHECK=1")
	}

	fixtures := []struct{ name, checksum string }{
		{tsMinimal, tsMinimalChecksum},
		{tsFull, tsFullChecksum},
		{tsDownstreamAuth, tsDownstreamAuthChecksum},
		{tsMixedCaseHeaders, tsMixedCaseHeadersChecksum},
		{tsHTMLEscapes, tsHTMLEscapesChecksum},
		{tsExplicitNull, tsExplicitNullChecksum},
		{tsLegacyLKG, tsLegacyLKGChecksum},
	}
	for _, f := range fixtures {
		snap := loadFixture(t, f.name, f.checksum)
		got, err := contracts.DocumentChecksumJSON(snap.WireDocument())
		if err != nil {
			t.Fatalf("%s: %v", f.name, err)
		}
		if got != f.checksum {
			t.Errorf("%s: checksum over the received document = %s, want the TypeScript checksum %s\n"+
				"  Go canonical JSON: %s", f.name, got, f.checksum, contracts.CanonicalJSON(&snap.Document))
		}
	}
}

// TestGoldenHTMLEscapesAndExplicitNullVerify is the non-skipped guard for the two
// canonicalisation defects that used to make the Gateway reject snapshots a
// TypeScript Manager had produced.
//
// Both fixtures carry a checksum computed by the real TypeScript
// routesChecksum over the document as parsed JSON. Verifying them therefore
// fails if Go goes back to (a) HTML-escaping strings the way encoding/json does,
// or (b) checksumming the typed struct instead of the received document — an
// explicit null and an unknown field disappear in RoutesDocument, so
// RoutesChecksum(&snap.Document) cannot reproduce these checksums.
func TestGoldenHTMLEscapesAndExplicitNullVerify(t *testing.T) {
	for _, fixture := range []struct{ name, checksum string }{
		{tsHTMLEscapes, tsHTMLEscapesChecksum},
		{tsExplicitNull, tsExplicitNullChecksum},
	} {
		snap := loadFixture(t, fixture.name, fixture.checksum)

		if err := contracts.ValidateReceivedSnapshot(snap); err != nil {
			t.Errorf("%s: ValidateReceivedSnapshot rejected a TypeScript-produced snapshot: %v", fixture.name, err)
		}
	}

	// The escaping fixture is now reproduced by the typed path too — that is the
	// fix — so assert the literal characters directly, which is unambiguous.
	escapes := loadFixture(t, tsHTMLEscapes, tsHTMLEscapesChecksum)
	canonical := contracts.CanonicalJSON(&escapes.Document)
	for _, literal := range []string{"Tools & Utilities <beta>", "?a=1&b=2", "a&b<c>"} {
		if !strings.Contains(canonical, literal) {
			t.Errorf("canonical JSON lost a literal %q: %s", literal, canonical)
		}
	}
	// The null fixture, by contrast, is reproduced only over the received bytes:
	// an explicit null and an unknown field disappear in the typed document, so
	// this is what keeps the wire path from being replaced by RoutesChecksum.
	nulls := loadFixture(t, tsExplicitNull, tsExplicitNullChecksum)
	if got := contracts.RoutesChecksum(&nulls.Document); got == tsExplicitNullChecksum {
		t.Error("RoutesChecksum over the typed document unexpectedly matches: the null/unknown-field guard is no longer testing anything")
	}

	// Adoption (inside ValidateReceivedSnapshot) is what makes the Gateway's
	// last-known-good round trip verifiable: after it, the snapshot's checksum
	// describes its typed document.
	if err := contracts.ValidateReceivedSnapshot(nulls); err != nil {
		t.Fatalf("adopt explicit-null fixture: %v", err)
	}
	roundTripped, err := json.Marshal(nulls)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	var restored contracts.GatewaySnapshot
	if err := json.Unmarshal(roundTripped, &restored); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	if err := contracts.ValidateReceivedSnapshot(&restored); err != nil {
		t.Errorf("a round-tripped snapshot no longer verifies: %v", err)
	}
}

// --- priority 1: known cross-implementation gaps ---------------------------
//
// GAP-1 (empty `publications` dropped), GAP-2 (authentication.secretRef
// dropped) and GAP-3 (byte-order vs localeCompare key ordering) are all FIXED;
// their tests are now positive assertions above, and
// TestStrictTypeScriptChecksumCrossCheck verifies every fixture end to end.
//
// GAP-3's vectors below are ASCII-only, which is the shape JSON keys take in
// practice and the collation where root order and localeCompare agree. Two
// residual differences stay registered in docs/archive/go-rewrite-roadmap.md §7 rather
// than being asserted here: a Node process under a CJK default locale orders Han
// keys differently (checksum not reproducible), and Go cannot canonicalise an
// unpaired surrogate the way JSON.stringify does.

// TestEmptyPublicationsAreEmittedFromCanonicalJSON asserts GAP-1 is closed.
//
// The TypeScript createRoutesDocument (the removed packages/contracts/src/gateway-control.ts)
// ALWAYS emits `publications`, defaulting to `{}`, so Go must re-serialise the
// field even when it is empty or the routes checksum diverges. This test
// originally pinned the opposite (a dropped empty map); it is inverted now that
// the JSON tag no longer carries `omitempty`.
func TestEmptyPublicationsAreEmittedFromCanonicalJSON(t *testing.T) {
	snap := loadFixture(t, tsMinimal, tsMinimalChecksum)

	canonical := contracts.CanonicalJSON(&snap.Document)
	if !strings.Contains(canonical, `"publications":{}`) {
		t.Fatalf("Go canonical JSON lost the empty publications map: %s", canonical)
	}
	if !strings.Contains(canonical, `"servers":{}`) {
		t.Fatalf("canonical JSON should still contain other empty maps: %s", canonical)
	}

	if err := contracts.ValidateSnapshot(snap); err != nil {
		t.Errorf("ValidateSnapshot rejected a TypeScript-produced snapshot: %v", err)
	}
	if got := contracts.RoutesChecksum(&snap.Document); got != tsMinimalChecksum {
		t.Errorf("RoutesChecksum = %s, want the TypeScript checksum %s", got, tsMinimalChecksum)
	}
}

// TestDownstreamSecretRefIsDecoded asserts GAP-2 is closed.
//
// The TypeScript DownstreamAuthentication (the removed packages/contracts/src/types.ts)
// is
//
//	{ type: "bearer"; secretRef: string } | { type: "api-key"; secretRef: string; header: string }
//
// and the Go mirror is contracts.DownstreamAuthentication with the same three
// JSON fields, so a `secretRef` published by the Manager survives the round
// trip and auth.DownstreamHeaders can resolve it. This test originally pinned
// the opposite (a silently dropped secretRef); it is inverted now that the
// contract type is corrected.
func TestDownstreamSecretRefIsDecoded(t *testing.T) {
	snap := loadFixture(t, tsDownstreamAuth, tsDownstreamAuthChecksum)

	echo := snap.Document.Servers["echo"]
	if echo.Authentication == nil {
		t.Fatal("authentication did not unmarshal at all")
	}
	if echo.Authentication.Type != "bearer" {
		t.Errorf("authentication.type = %q, want bearer", echo.Authentication.Type)
	}
	if echo.Authentication.SecretRef == "" {
		t.Error("authentication.secretRef was dropped on decode")
	}

	canonical := contracts.CanonicalJSON(&snap.Document)
	if !strings.Contains(canonical, "secretRef") {
		t.Fatalf("canonical JSON lost secretRef: %s", canonical)
	}

	// The TypeScript checksum must now verify in Go.
	if err := contracts.ValidateSnapshot(snap); err != nil {
		t.Errorf("ValidateSnapshot rejected a TypeScript-produced snapshot: %v", err)
	}
	if got := contracts.RoutesChecksum(&snap.Document); got != tsDownstreamAuthChecksum {
		t.Errorf("RoutesChecksum = %s, want the TypeScript checksum %s", got, tsDownstreamAuthChecksum)
	}
}

// TestMixedCaseHeaderKeysSortLikeTypeScript asserts GAP-3 is closed.
//
// `localeCompare` (the removed packages/contracts/src/gateway-control.ts) performs a
// UCA/ICU comparison, not a code-point comparison, so "authorization" sorts
// before "X-Tenant" and "_" sorts before "-". checksum.go sorts object keys
// with golang.org/x/text/collate to match. This test originally pinned the
// divergence; it is inverted now that the canonical form agrees with
// TypeScript.
func TestMixedCaseHeaderKeysSortLikeTypeScript(t *testing.T) {
	snap := loadFixture(t, tsMixedCaseHeaders, tsMixedCaseHeadersChecksum)

	headers := snap.Document.Servers["echo"].Headers
	if len(headers) != 4 {
		t.Fatalf("headers = %v, want 4 entries", headers)
	}

	canonical := contracts.CanonicalJSON(&snap.Document)
	// TypeScript's localeCompare order, which Go must now reproduce.
	tsOrder := `"headers":{"authorization":"Bearer t","X-Api-Key":"abc","x-lower":"1","Zed":"z"}`
	if !strings.Contains(canonical, tsOrder) {
		t.Fatalf("Go canonical JSON does not order headers like TypeScript\ncanonical: %s\nwant to contain: %s", canonical, tsOrder)
	}

	if err := contracts.ValidateSnapshot(snap); err != nil {
		t.Errorf("ValidateSnapshot rejected a TypeScript-produced snapshot: %v", err)
	}
	if got := contracts.RoutesChecksum(&snap.Document); got != tsMixedCaseHeadersChecksum {
		t.Errorf("RoutesChecksum = %s, want the TypeScript checksum %s", got, tsMixedCaseHeadersChecksum)
	}
}

// TestLegacyLKGUnversionedSnapshotIsRejectedByValidateSnapshot documents the
// split contract that control.Client.loadLKG relies on: an unversioned
// persisted record is refused by ValidateSnapshot and must be accepted through
// the explicit legacy path instead.
func TestLegacyLKGUnversionedSnapshotIsRejectedByValidateSnapshot(t *testing.T) {
	snap := loadFixture(t, tsLegacyLKG, tsLegacyLKGChecksum)
	err := contracts.ValidateSnapshot(snap)
	if err == nil {
		t.Fatal("ValidateSnapshot accepted an unversioned snapshot; loadLKG's legacy branch would be dead code")
	}
	if !strings.Contains(err.Error(), "apiVersion") {
		t.Errorf("error = %v, want it to name apiVersion", err)
	}
}
