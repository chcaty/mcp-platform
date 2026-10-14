package contracts

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// CanonicalJSON produces deterministic JSON for publication drift checks.
// This must match the TypeScript canonicalJson in tool-publications.ts.
func CanonicalJSON(v any) string {
	return string(stableJSON(v))
}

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
