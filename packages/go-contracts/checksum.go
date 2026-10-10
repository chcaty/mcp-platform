package contracts

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// stableKeyCollator reproduces JavaScript's `a.localeCompare(b)`, which is what
// the TypeScript `stableJson` uses to order object keys
// (the removed packages/contracts/src/gateway-control.ts). localeCompare performs a
// UCA/ICU comparison, NOT a code-point comparison: ASCII punctuation sorts
// before digits, and "a-b" sorts before "aB" at the primary level. Byte-order
// sorting therefore disagrees with TypeScript whenever a key map mixes case or
// contains punctuation — exactly what HTTP header maps do.
//
// `language.Und` is the root collation, which is the collation Node uses when
// the process locale is the container default (C/en-US). Measured against
// `localeCompare` under LANG=en_US.UTF-8, C.UTF-8 and de_DE.UTF-8, the two agree
// on the identifier shapes JSON keys actually take, which is why root collation
// is the right pin for a platform whose images set no locale.
//
// Registered residual difference (docs/archive/go-rewrite-roadmap.md §7): localeCompare
// reads the *runtime* default locale, so a Node process started under a CJK
// default locale orders Han characters differently from root collation. Measured
// under LANG=zh_CN.UTF-8, `["中","日"]` sorts as 日 before 中 while root
// collation keeps the code-point order 中 before 日. A checksum the TypeScript
// Manager computed in such an environment over a document with non-ASCII keys
// (a server id, a publication id) therefore cannot be reproduced here. The
// Gateway fails closed on the mismatch — it keeps its previous revision — so the
// cost is a stale route table, not a wrong one.
//
// collate.Collator is explicitly NOT safe for concurrent use — it reuses an
// internal iterator — and RoutesChecksum runs on arbitrary goroutines (the
// Gateway validates snapshots from its own control client). A single shared
// instance corrupts that iterator and panics with
// "index out of range in collate.iter.nextPrimary", so collators are pooled:
// one instance per goroutine at a time, no cross-goroutine sharing.
var stableKeyCollators = sync.Pool{
	New: func() any { return collate.New(language.Und) },
}

// sortStableKeys orders object keys the way `localeCompare` does.
//
// The order it produces is TOTAL: a collation tie is broken on the raw bytes.
// The collator returns 0 for two keys that differ only in a way UCA does not
// weigh at any level — an NFC/NFD pair ("é" vs "e\u0301"), a Hangul jamo and
// syllable spelling, a key carrying a U+200B the collation ignores — and a
// comparator that answers `false` for both (i, j) and (j, i) leaves the pair in
// whatever order the input held. The input is built by `for k := range val` over
// a Go map, whose iteration order is deliberately randomised, so such a document
// had several canonical forms and several checksums: measured on this package,
// 2000 calls of DocumentChecksumJSON over {"é":1,"e\u0301":2,"à":3,"a\u0300":4}
// produced three distinct checksums. The Manager publishes the one it computed
// and the Gateway recomputes another over the same bytes, so
// ValidateSnapshotDocument fails and the Gateway silently keeps its previous
// revision forever.
//
// TypeScript cannot be reproduced here even in principle: `Array.prototype.sort`
// with `localeCompare` is stable, so Node leaves a collation tie in the object's
// INSERTION order, which a document received as JSON no longer carries and a Go
// map never had. Pinning a total order is therefore the only option that gives
// one document one checksum; byte order is the tie-break because it is the order
// a JSON parse and a Go map agree on.
//
// This does not change the relative order of any pair the collator separates, so
// every golden checksum produced before the tie-break stays byte-identical.
func sortStableKeys(keys []string) {
	collator := stableKeyCollators.Get().(*collate.Collator)
	defer stableKeyCollators.Put(collator)
	sort.SliceStable(keys, func(i, j int) bool {
		if order := collator.CompareString(keys[i], keys[j]); order != 0 {
			return order < 0
		}
		// Collation-equal but distinct: order them by their bytes.
		return keys[i] < keys[j]
	})
}

// RoutesChecksum computes the SHA-256 checksum of a RoutesDocument using
// stable JSON serialization (sorted keys, no undefined values).
//
// It checksums the typed document, which is what a Manager that builds a
// document in Go needs, and what a snapshot checksums once it has been adopted
// (see ValidateReceivedSnapshot). A document that arrived as JSON is verified
// over its received bytes instead, with DocumentChecksumJSON — those bytes carry
// what the typed struct cannot, and the TypeScript implementation hashes them.
func RoutesChecksum(doc *RoutesDocument) string {
	return checksumOf(doc)
}

// checksumOf returns the SHA-256 of one value's stable JSON encoding.
func checksumOf(value any) string {
	h := sha256.Sum256(stableJSON(value))
	return hex.EncodeToString(h[:])
}

// DocumentChecksumJSON returns the checksum the wire contract defines for a
// document that is still raw JSON, which is what a snapshot received on the wire
// or read out of a database column carries.
func DocumentChecksumJSON(document json.RawMessage) (string, error) {
	decoder := json.NewDecoder(bytes.NewReader(document))
	// Numbers stay json.Number so a literal outside float64's range is
	// canonicalised the way JSON.stringify canonicalises it (it becomes null)
	// instead of failing the whole snapshot. See the json.Number case in
	// stableJSON.
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return "", fmt.Errorf("decode snapshot document: %w", err)
	}
	// The payload must be exactly ONE document. Decode stops at the end of the
	// first top-level JSON value and silently ignores whatever follows it, so
	// `{"a":1} trailing` and `{"a":1}{"b":2}` used to checksum as `{"a":1}`:
	// bytes that are not one document were validated as one, where
	// json.Unmarshal — and JavaScript's JSON.parse, which the TypeScript Manager
	// used — reject them. Trailing whitespace is not data, so it stays accepted.
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			return "", fmt.Errorf("decode snapshot document: unexpected data after the document: %w", err)
		}
		return "", errors.New("decode snapshot document: unexpected data after the document")
	}
	return checksumOf(value), nil
}

// ValidateSnapshotDocument verifies that checksum is the checksum of a document
// that is still raw JSON, i.e. a document read out of a database column.
//
// It exists for callers that hold the value rather than a decoded envelope:
// checksumming the typed document instead would hash a value the writer never
// hashed, so a snapshot from the TypeScript Manager could be rejected.
func ValidateSnapshotDocument(checksum string, document json.RawMessage) error {
	expected, err := DocumentChecksumJSON(document)
	if err != nil {
		return err
	}
	if checksum != expected {
		return fmt.Errorf("checksum mismatch: got %s, want %s", checksum, expected)
	}
	return nil
}

// RebaseChecksum re-derives ChecksumSHA256 from the typed document and drops the
// received bytes, making the snapshot describe one value again.
//
// Call it once the received bytes have been verified (ValidateReceivedSnapshot
// does both): from that point on the typed document is authoritative, so a later
// edit is caught by ValidateSnapshot, and a re-encode — the Gateway's
// last-known-good file, a Manager restart re-serving the row — still verifies.
func (s *GatewaySnapshot) RebaseChecksum() {
	s.ChecksumSHA256 = RoutesChecksum(&s.Document)
	s.documentJSON = nil
}

// ValidateReceivedSnapshot verifies a snapshot that was decoded from JSON.
//
// It checks the envelope like ValidateSnapshot, applies the routes-document
// shape check every accepted snapshot must pass (validateRoutesDocumentShape),
// and verifies the checksum over the document's received bytes when they are
// present — the value the TypeScript Manager hashed — and only then rebases the
// snapshot onto its typed document. A snapshot built in Go has no received bytes
// and is verified as it stands.
func ValidateReceivedSnapshot(snap *GatewaySnapshot) error {
	if err := snap.validateEnvelope(); err != nil {
		return err
	}
	if err := validateRoutesDocumentShape(&snap.Document, snap.WireDocument()); err != nil {
		return err
	}
	if raw := snap.WireDocument(); len(raw) > 0 {
		if err := ValidateSnapshotDocument(snap.ChecksumSHA256, raw); err != nil {
			return err
		}
		snap.RebaseChecksum()
		return nil
	}
	return snap.validateChecksum()
}

// ValidateSnapshot verifies the envelope version, kind, and checksum.
//
// The checksum is taken over the typed document: this is the check for a
// snapshot Go assembled itself, and for one that ValidateReceivedSnapshot has
// already adopted. Use ValidateReceivedSnapshot for bytes straight off the wire.
func ValidateSnapshot(snap *GatewaySnapshot) error {
	if err := snap.validateEnvelope(); err != nil {
		return err
	}
	return snap.validateChecksum()
}

// ValidateLegacySnapshot verifies a persisted snapshot that predates the
// apiVersion/kind envelope, and normalises it onto the current one.
//
// The TypeScript parseGatewaySnapshot's `allowLegacy` option drops only the
// envelope requirement: it still demands a positive revision, a routes-document
// shape, and the checksum over the received value. The Go port skipped all
// three, so a truncated or hand-edited last-known-good file — the input the
// Gateway derives routing and authorization from — was adopted unverified.
//
// WireDocument is what makes the checksum check meaningful here: it holds the
// document exactly as the file wrote it, which is the value the checksum was
// computed over.
func ValidateLegacySnapshot(snap *GatewaySnapshot) error {
	if snap.Revision <= 0 {
		return fmt.Errorf("invalid revision: %d", snap.Revision)
	}
	if err := validateRoutesDocumentShape(&snap.Document, snap.WireDocument()); err != nil {
		return err
	}
	if raw := snap.WireDocument(); len(raw) > 0 {
		if err := ValidateSnapshotDocument(snap.ChecksumSHA256, raw); err != nil {
			return err
		}
	} else if err := snap.validateChecksum(); err != nil {
		return err
	}
	// parseGatewaySnapshot returned a normalised object carrying the current
	// envelope; do the same so everything downstream sees one shape.
	snap.APIVersion = GatewayControlAPIVersion
	snap.Kind = GatewaySnapshotKind
	snap.RebaseChecksum()
	return nil
}

// validateRoutesDocumentShape applies the structural requirements the TypeScript
// isRoutesDocument enforced on every accepted snapshot — the legacy-LKG path and
// the received-snapshot path share this one helper so the two cannot drift.
//
// document is the decoded RoutesDocument; received is the document's bytes as
// they arrived (nil for a document Go assembled itself). The received bytes are
// checked whenever they exist, because four of the rules tell an absent member
// apart from a zero value, which the typed struct cannot express: an absent
// `expose` is not a boolean, `grants: null` is not an array while `[]` is, an
// absent `claimMapping` is falsy while `{}` is not, and `publications` must be
// an object rather than null. A document with no received bytes is re-encoded
// and checked in the same shape, which is exact for it: the struct's json tags
// emit every member the wire contract requires.
//
// Two deliberate differences from the reference implementation are worth
// spelling out, because both are places where this port is stricter or looser
// than isRoutesDocument rather than identical to it:
//
//   - displayName must be a NON-EMPTY string. TypeScript only required a string,
//     so it accepted "". An entry with no display name is not one the Manager
//     ever publishes, and refusing it costs a fail-closed revision rather than a
//     route.
//   - `"publications": null` is accepted where TypeScript rejected it. Go's nil
//     map marshals as null, so a snapshot whose document omitted `publications`
//     (legal: the member is additive) is re-persisted by the Gateway as
//     `"publications":null`. Rejecting null would make the Gateway refuse the
//     last-known-good file it wrote itself one restart earlier — see
//     apps/gateway-go/data/gateway-routes-lkg.json, whose document has no
//     publications member at all. Absent and null both mean "no publications".
//
// TypeScript's remaining entry rules are deliberately NOT ported:
// isRouteServerEntry rejects `"autoscaling": null`, but the explicit-null
// fixture that exercises the wire path carries exactly that, the field is
// advisory where it is consumed, and its target number is explicitly not
// validated upstream; and isRoutePodEntry's podId/status rules guard a replica
// selector rather than the document's identity.
func validateRoutesDocumentShape(document *RoutesDocument, received json.RawMessage) error {
	if document.Version != 1 {
		return fmt.Errorf("unsupported document version: %d", document.Version)
	}
	if len(received) == 0 {
		encoded, err := json.Marshal(document)
		if err != nil {
			return fmt.Errorf("not a routes document: %w", err)
		}
		received = encoded
	}
	var value map[string]any
	if err := json.Unmarshal(received, &value); err != nil {
		return fmt.Errorf("not a routes document: %w", err)
	}
	// typeof document.generatedAt === "string"
	if _, ok := value["generatedAt"].(string); !ok {
		return errors.New("not a routes document: generatedAt must be a string")
	}
	// Array.isArray(document.grants)
	if _, ok := value["grants"].([]any); !ok {
		return errors.New("not a routes document: grants must be an array")
	}
	// Boolean(document.claimMapping): an absent or null member is falsy.
	if !jsonTruthy(value["claimMapping"]) {
		return errors.New("not a routes document: claimMapping must be present")
	}
	// publications === undefined || (typeof publications === "object" && !== null),
	// relaxed to also accept null: see the doc comment.
	if publications, present := value["publications"]; present && publications != nil {
		if _, ok := publications.(map[string]any); !ok {
			return errors.New("not a routes document: publications must be an object")
		}
	}
	// typeof document.servers === "object" && document.servers !== null
	servers, ok := value["servers"].(map[string]any)
	if !ok {
		return errors.New("not a routes document: servers must be an object")
	}
	for id, raw := range servers {
		entry, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("not a routes document: server %q is not an object", id)
		}
		if err := validateRouteServerEntry(id, entry); err != nil {
			return err
		}
	}
	return nil
}

// validateRouteServerEntry mirrors isRouteServerEntry: a server entry is
// routable when it names at least one address — the service URL, or at least one
// Pod — and carries the transport, exposure and display name the data plane
// reads. Rejecting an entry with none of those keeps a truncated or hand-edited
// snapshot from silently black-holing a server.
func validateRouteServerEntry(id string, entry map[string]any) error {
	if transport, _ := entry["transport"].(string); transport != "http" {
		return fmt.Errorf("not a routes document: server %q must declare transport \"http\"", id)
	}
	if _, ok := entry["expose"].(bool); !ok {
		return fmt.Errorf("not a routes document: server %q must declare a boolean expose", id)
	}
	displayName, _ := entry["displayName"].(string)
	if displayName == "" {
		return fmt.Errorf("not a routes document: server %q must declare a non-empty displayName", id)
	}
	url, _ := entry["url"].(string)
	pods, podsIsArray := entry["pods"].([]any)
	if url == "" && len(pods) == 0 {
		return fmt.Errorf("not a routes document: server %q is not routable: it declares neither a url nor any pods", id)
	}
	if podsIsArray {
		for index, rawPod := range pods {
			pod, ok := rawPod.(map[string]any)
			if !ok {
				return fmt.Errorf("not a routes document: server %q pod %d is not an object", id, index)
			}
			if podURL, _ := pod["url"].(string); podURL == "" {
				return fmt.Errorf("not a routes document: server %q pod %d must declare a non-empty url", id, index)
			}
		}
	}
	return nil
}

// jsonTruthy mirrors the JavaScript truthiness test `Boolean(value)` the
// TypeScript isRoutesDocument applied to claimMapping: null, false, 0 and the
// empty string are falsy, everything else — including {} and [] — is truthy.
func jsonTruthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case float64:
		return typed != 0
	}
	return true
}

func (s *GatewaySnapshot) validateEnvelope() error {
	if s.APIVersion != GatewayControlAPIVersion {
		return fmt.Errorf("unsupported apiVersion: %q", s.APIVersion)
	}
	if s.Kind != GatewaySnapshotKind {
		return fmt.Errorf("unsupported kind: %q", s.Kind)
	}
	if s.Revision <= 0 {
		return fmt.Errorf("invalid revision: %d", s.Revision)
	}
	return nil
}

func (s *GatewaySnapshot) validateChecksum() error {
	expected := RoutesChecksum(&s.Document)
	if s.ChecksumSHA256 != expected {
		return fmt.Errorf("checksum mismatch: got %s, want %s", s.ChecksumSHA256, expected)
	}
	return nil
}

// stableJSON produces deterministic JSON by sorting object keys recursively.
// This must match the TypeScript `stableJson` function in gateway-control.ts.
//
// It is a byte contract, not a general-purpose encoder, so it deliberately
// mirrors `JSON.stringify` rather than encoding/json: strings keep `<`, `>`,
// `&`, U+2028 and U+2029 literal (appendJSONString), present-but-null values
// stay in the output, and only `undefined` would be dropped — which cannot occur
// in a value decoded from JSON.
//
// Numbers are re-encoded by encoding/json from a float64. That agrees with
// JavaScript's Number formatting on every shape measured, including exponents
// such as 1e-7 (`1e-7`, not `1e-07` — encoding/json strips the leading zero
// too), 1e21, and integers past 2^53, where both sides round the same way.
// Negative zero is normalised to `0` and NaN/±Inf to `null`, matching
// `JSON.stringify`.
//
// Known residual difference (registered in docs/archive/go-rewrite-roadmap.md §7): a
// lone surrogate. `JSON.stringify` emits the escape (`"\ud800"`) because a
// JavaScript string may hold an unpaired surrogate, while Go's decoder replaces
// the escape with U+FFFD before this encoder sees it. The received-bytes path
// does not close the gap either: DocumentChecksumJSON decodes the document into
// a value first, so it substitutes exactly the same way. A TypeScript checksum
// over a document holding an unpaired surrogate therefore cannot be reproduced
// here, and such a snapshot is rejected — fail-closed, so the Gateway keeps its
// previous revision.
//
// Closing it needs a canonicaliser over the raw JSON *text* that preserves
// string escapes (and sorts keys by the decoded value), not another decoded
// path: the substitution happens in the decoder, before any encoder runs.
func stableJSON(v any) []byte {
	switch val := v.(type) {
	case nil:
		return []byte("null")
	case bool:
		if val {
			return []byte("true")
		}
		return []byte("false")
	case float64:
		// `JSON.stringify` writes `0` for negative zero, where encoding/json
		// writes `-0`, and it has no NaN/Infinity literal so it writes `null`
		// where encoding/json refuses to encode at all.
		if val == 0 {
			return []byte("0")
		}
		if math.IsNaN(val) || math.IsInf(val, 0) {
			return []byte("null")
		}
		b, _ := json.Marshal(val)
		return b
	case json.Number:
		// The received-bytes path decodes numbers as json.Number (see
		// DocumentChecksumJSON) so a literal outside float64's range does not
		// abort the decode. JavaScript has one number type: JSON.parse rounds to
		// a float64, a literal beyond that range becomes Infinity, and
		// JSON.stringify writes Infinity as null. Parsing here reproduces both:
		// in-range values go through the float64 case above, out-of-range ones
		// become null instead of failing the whole snapshot.
		parsed, err := strconv.ParseFloat(val.String(), 64)
		if err != nil {
			return []byte("null")
		}
		return stableJSON(parsed)
	case int:
		b, _ := json.Marshal(val)
		return b
	case int64:
		b, _ := json.Marshal(val)
		return b
	case string:
		return appendJSONString(nil, val)
	case []any:
		result := []byte{'['}
		for i, item := range val {
			if i > 0 {
				result = append(result, ',')
			}
			result = append(result, stableJSON(item)...)
		}
		result = append(result, ']')
		return result
	case map[string]any:
		keys := make([]string, 0, len(val))
		// Every present key is emitted, including one whose value is JSON null:
		// stableJson filters only `undefined` (gateway-control.ts `entry !==
		// undefined`), and a JSON document cannot contain undefined, so a null
		// that arrived on the wire must stay in the canonical form. Skipping nil
		// values here used to make a TypeScript-produced checksum unverifiable.
		for k := range val {
			keys = append(keys, k)
		}
		sortStableKeys(keys)
		result := []byte{'{'}
		first := true
		for _, k := range keys {
			if !first {
				result = append(result, ',')
			}
			first = false
			result = appendJSONString(result, k)
			result = append(result, ':')
			result = append(result, stableJSON(val[k])...)
		}
		result = append(result, '}')
		return result
	default:
		// For structs, marshal to map first then sort.
		raw, err := json.Marshal(val)
		if err != nil {
			// encoding/json refuses NaN and ±Inf outright. `JSON.stringify`
			// writes `null` for them, so replace them and retry: collapsing the
			// whole document to "null" here gave every document that contained a
			// non-finite number the same checksum, and made it identical to the
			// checksum of a null document.
			raw, err = json.Marshal(sanitizeNonFinite(reflect.ValueOf(val)))
			if err != nil {
				return []byte("null")
			}
		}
		var m any
		if err := json.Unmarshal(raw, &m); err != nil {
			return raw
		}
		return stableJSON(m)
	}
}

// appendJSONString encodes one string the way `JSON.stringify` does.
//
// encoding/json's Marshal is not usable here: it escapes `<`, `>`, `&` (and
// always U+2028/U+2029) so that JSON can be embedded in HTML. This checksum is a
// cross-language byte contract with the TypeScript implementation, which uses
// `JSON.stringify` — a value containing `&` therefore has to stay literal, or a
// TypeScript Manager and a Go Gateway disagree about the same document.
//
// Only the escapes JSON requires are produced: `"`, `\` and the control
// characters, using the short forms `JSON.stringify` uses. Bytes above 0x7f are
// copied through unchanged, so UTF-8 text and U+2028/U+2029 stay literal.
func appendJSONString(dst []byte, value string) []byte {
	dst = append(dst, '"')
	for index := 0; index < len(value); index++ {
		character := value[index]
		switch {
		case character == '"' || character == '\\':
			dst = append(dst, '\\', character)
		case character == '\b':
			dst = append(dst, '\\', 'b')
		case character == '\f':
			dst = append(dst, '\\', 'f')
		case character == '\n':
			dst = append(dst, '\\', 'n')
		case character == '\r':
			dst = append(dst, '\\', 'r')
		case character == '\t':
			dst = append(dst, '\\', 't')
		case character < 0x20:
			dst = append(dst, '\\', 'u', '0', '0', hexDigits[character>>4], hexDigits[character&0x0f])
		default:
			dst = append(dst, character)
		}
	}
	return append(dst, '"')
}

const hexDigits = "0123456789abcdef"

// sanitizeNonFinite rebuilds a value as a JSON-shaped tree in which NaN and ±Inf
// have become nil, which encoding/json renders as `null` — what `JSON.stringify`
// writes for them, since JavaScript has no literal for either.
//
// It is only reached once encoding/json has already refused the value, so a
// document that encodes today is untouched. Shapes it does not model (custom
// marshalers, embedded fields) fall through to the value as it stands, keeping
// the previous fallback rather than changing behaviour on the happy path.
func sanitizeNonFinite(value reflect.Value) any {
	if !value.IsValid() {
		return nil
	}
	switch value.Kind() {
	case reflect.Pointer, reflect.Interface:
		if value.IsNil() {
			return nil
		}
		return sanitizeNonFinite(value.Elem())
	case reflect.Float32, reflect.Float64:
		number := value.Float()
		if math.IsNaN(number) || math.IsInf(number, 0) {
			return nil
		}
		return value.Interface()
	case reflect.Struct:
		fields := make(map[string]any)
		structType := value.Type()
		for index := 0; index < structType.NumField(); index++ {
			field := structType.Field(index)
			if !field.IsExported() {
				continue
			}
			name, omitEmpty := jsonFieldName(field)
			if name == "-" {
				continue
			}
			fieldValue := value.Field(index)
			if omitEmpty && isEmptyJSONValue(fieldValue) {
				continue
			}
			fields[name] = sanitizeNonFinite(fieldValue)
		}
		return fields
	case reflect.Map:
		if value.IsNil() {
			return nil
		}
		entries := make(map[string]any, value.Len())
		iterator := value.MapRange()
		for iterator.Next() {
			entries[fmt.Sprint(iterator.Key().Interface())] = sanitizeNonFinite(iterator.Value())
		}
		return entries
	case reflect.Slice, reflect.Array:
		if value.Kind() == reflect.Slice && value.IsNil() {
			return nil
		}
		// encoding/json encodes a []byte as base64 text, not as an array of
		// numbers, so hand it back untouched.
		if value.Kind() == reflect.Slice && value.Type().Elem().Kind() == reflect.Uint8 {
			return value.Interface()
		}
		items := make([]any, 0, value.Len())
		for index := 0; index < value.Len(); index++ {
			items = append(items, sanitizeNonFinite(value.Index(index)))
		}
		return items
	default:
		return value.Interface()
	}
}

// jsonFieldName reports the JSON name of a struct field and whether it carries
// omitempty. Embedded fields are not promoted: this only runs on the fallback
// path, where the value already failed to encode.
func jsonFieldName(field reflect.StructField) (string, bool) {
	tag := field.Tag.Get("json")
	if tag == "" {
		return field.Name, false
	}
	name, options, _ := strings.Cut(tag, ",")
	if name == "" {
		name = field.Name
	}
	return name, strings.Contains(options, "omitempty")
}

// isEmptyJSONValue mirrors encoding/json's omitempty test, which is not
// reflect.Value.IsZero: a zero struct is not empty to encoding/json.
func isEmptyJSONValue(value reflect.Value) bool {
	switch value.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return value.Len() == 0
	case reflect.Bool:
		return !value.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return value.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return value.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return value.Float() == 0
	case reflect.Interface, reflect.Pointer:
		return value.IsNil()
	}
	return false
}
