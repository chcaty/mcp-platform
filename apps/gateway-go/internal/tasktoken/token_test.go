package tasktoken

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
)

// Roadmap priority 4: "Task token round-trip: encode/decode 对称 + owner
// binding". Security-critical, so the negative cases are the point of this
// file.

const testKey = "task-signing-key-1"
const testKeyPrev = "task-signing-key-0"

func user(issuer, subject string) *contracts.UserContext {
	return &contracts.UserContext{
		Issuer:  issuer,
		Subject: subject,
		Groups:  []string{},
		Roles:   []string{},
		Claims:  map[string]any{},
	}
}

func sampleRoute() Route {
	return Route{
		SourceServerID:   "echo",
		DownstreamTaskID: "task-123",
		AuthorizationID:  "authz-1",
		AuditServerID:    "echo",
		Detail:           "tools/call say",
	}
}

// signWith mirrors the production signing scheme so tests can craft tokens that
// are correctly signed but malformed in the payload. If the signing domain
// changes, these tests fail loudly rather than silently passing.
func signWith(secret, encoded string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("mcp-platform-task-v1\n"))
	mac.Write([]byte(encoded))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func craftToken(t *testing.T, secret string, payload map[string]any) string {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(data)
	return fmt.Sprintf("mpt1.%s.%s", encoded, signWith(secret, encoded))
}

func basePayload(u *contracts.UserContext) map[string]any {
	return map[string]any{
		"version":          1,
		"owner":            taskOwnerHashBase64URL(u),
		"sourceServerId":   "echo",
		"downstreamTaskId": "task-123",
		"authorizationId":  "authz-1",
		"auditServerId":    "echo",
	}
}

// --- round-trip symmetry ---------------------------------------------------

func TestTokenCodecRoundTripSymmetry(t *testing.T) {
	owner := user("https://keycloak.example/realms/platform", "user-1")
	codec := New([]string{testKey})

	expires := time.Now().Add(time.Hour).UnixMilli()
	want := sampleRoute()
	want.ExpiresAt = &expires
	want.TargetID = "stable-runtime-target"

	token, err := codec.Encode(want, owner)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !strings.HasPrefix(token, "mpt1.") {
		t.Errorf("token %q does not carry the mpt1 prefix", token)
	}
	if strings.Count(token, ".") != 2 {
		t.Errorf("token %q does not have exactly three dot-separated parts", token)
	}

	got, err := codec.Decode(token, owner)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got.SourceServerID != want.SourceServerID {
		t.Errorf("SourceServerID = %q, want %q", got.SourceServerID, want.SourceServerID)
	}
	if got.DownstreamTaskID != want.DownstreamTaskID {
		t.Errorf("DownstreamTaskID = %q, want %q", got.DownstreamTaskID, want.DownstreamTaskID)
	}
	if got.AuthorizationID != want.AuthorizationID {
		t.Errorf("AuthorizationID = %q, want %q", got.AuthorizationID, want.AuthorizationID)
	}
	if got.AuditServerID != want.AuditServerID {
		t.Errorf("AuditServerID = %q, want %q", got.AuditServerID, want.AuditServerID)
	}
	if got.Detail != want.Detail {
		t.Errorf("Detail = %q, want %q", got.Detail, want.Detail)
	}
	if got.TargetID != want.TargetID {
		t.Errorf("TargetID = %q, want %q", got.TargetID, want.TargetID)
	}
	if got.ExpiresAt == nil || *got.ExpiresAt != expires {
		t.Errorf("ExpiresAt = %v, want %d", got.ExpiresAt, expires)
	}

	// Encoding is deterministic for the same inputs.
	again, err := codec.Encode(want, owner)
	if err != nil {
		t.Fatalf("Encode (second): %v", err)
	}
	if again != token {
		t.Errorf("Encode is not deterministic:\n first=%s\nsecond=%s", token, again)
	}
}

func TestTokenSizeLimitIsSymmetric(t *testing.T) {
	codec, owner := New([]string{testKey}), user("iss", "sub")
	// Find the actual serialized boundary, including owner and routing fields.
	low, high := 1, maxTokenLength
	for low < high {
		length := (low + high + 1) / 2
		route := sampleRoute()
		route.DownstreamTaskID = strings.Repeat("x", length)
		if _, err := codec.Encode(route, owner); err == nil {
			low = length
		} else {
			high = length - 1
		}
	}
	route := sampleRoute()
	route.DownstreamTaskID = strings.Repeat("x", low)
	token, err := codec.Encode(route, owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := codec.Decode(token, owner); err != nil {
		t.Fatalf("largest issued token cannot be decoded: %v", err)
	}
	route.DownstreamTaskID += "x"
	if token, err := codec.Encode(route, owner); !errors.Is(err, ErrInvalid) || token != "" {
		t.Fatalf("oversized route returned token length %d, error %v", len(token), err)
	}
	if _, err := codec.Decode(strings.Repeat("x", maxTokenLength+1), owner); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversized input accepted: %v", err)
	}
}

func TestTokenCodecRoundTripWithoutOptionalFields(t *testing.T) {
	owner := user("iss", "sub")
	codec := New([]string{testKey})

	token, err := codec.Encode(sampleRoute(), owner)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	got, err := codec.Decode(token, owner)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got.ExpiresAt != nil {
		t.Errorf("ExpiresAt = %v, want nil", got.ExpiresAt)
	}
	// Detail is omitted from the wire form when empty; it must decode to "".
	if got.Detail != "tools/call say" {
		t.Errorf("Detail = %q", got.Detail)
	}

	empty := sampleRoute()
	empty.Detail = ""
	token, err = codec.Encode(empty, owner)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	got, err = codec.Decode(token, owner)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got.Detail != "" {
		t.Errorf("Detail = %q, want empty", got.Detail)
	}
}

// --- owner binding ---------------------------------------------------------

func TestTokenCodecOwnerBinding(t *testing.T) {
	codec := New([]string{testKey})
	owner := user("https://keycloak.example/realms/platform", "user-1")
	token, err := codec.Encode(sampleRoute(), owner)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}

	rejections := map[string]*contracts.UserContext{
		"different subject": user("https://keycloak.example/realms/platform", "user-2"),
		"different issuer":  user("https://other.example/realms/platform", "user-1"),
		"both different":    user("https://other.example/realms/other", "user-2"),
		"empty subject":     user("https://keycloak.example/realms/platform", ""),
		"empty issuer":      user("", "user-1"),
		"nil-ish user":      {Issuer: "", Subject: ""},
	}
	for name, other := range rejections {
		t.Run(name, func(t *testing.T) {
			if _, err := codec.Decode(token, other); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Decode for %s = %v, want ErrInvalidTaskToken", name, err)
			}
		})
	}

	// The legitimate owner still succeeds.
	if _, err := codec.Decode(token, owner); err != nil {
		t.Fatalf("legitimate owner rejected: %v", err)
	}
}

// TestTokenCodecOwnerBindingIsIssuerAndSubjectOnly documents the exact scope of
// the binding. taskOwnerHashBase64URL hashes issuer \0 subject only, matching
// the TypeScript reference (the removed apps/gateway/src/task-routing.ts:30), so mutable
// per-request claims such as username, roles, groups and tenant are NOT part of
// the identity. A token therefore survives a profile change for the same
// principal, but is also reusable by a different tenant that presents the same
// (issuer, subject) pair. See the report: this is a hardening note, not a
// divergence from the TypeScript Gateway.
func TestTokenCodecOwnerBindingIsIssuerAndSubjectOnly(t *testing.T) {
	codec := New([]string{testKey})
	owner := user("iss", "sub")
	owner.TenantID = "tenant-a"
	owner.Username = "alice"
	owner.Roles = []string{"admin"}

	token, err := codec.Encode(sampleRoute(), owner)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}

	sameSubjectDifferentClaims := user("iss", "sub")
	sameSubjectDifferentClaims.TenantID = "tenant-b"
	sameSubjectDifferentClaims.Username = "bob"
	sameSubjectDifferentClaims.Roles = []string{"viewer"}
	sameSubjectDifferentClaims.Email = "bob@example.com"

	if _, err := codec.Decode(token, sameSubjectDifferentClaims); err != nil {
		t.Fatalf("Decode with the same (issuer, subject) but different claims = %v; "+
			"the binding is documented as issuer+subject only", err)
	}
	if OwnerHash(owner) != OwnerHash(sameSubjectDifferentClaims) {
		t.Error("TaskOwnerHash must depend only on (issuer, subject), so these must be equal")
	}
}

func TestTaskOwnerHashProperties(t *testing.T) {
	a := user("iss-a", "sub")
	b := user("iss-b", "sub")
	c := user("iss-a", "other")

	ha := OwnerHash(a)
	if len(ha) != 64 {
		t.Errorf("TaskOwnerHash length = %d, want 64 hex chars", len(ha))
	}
	if OwnerHash(a) != ha {
		t.Error("TaskOwnerHash is not stable")
	}
	if OwnerHash(b) == ha {
		t.Error("different issuers must produce different hashes")
	}
	if OwnerHash(c) == ha {
		t.Error("different subjects must produce different hashes")
	}

	// The NUL separator must prevent concatenation ambiguity:
	// ("ab","c") and ("a","bc") must not collide.
	if OwnerHash(user("ab", "c")) == OwnerHash(user("a", "bc")) {
		t.Error("issuer/subject boundary is ambiguous: the NUL separator is missing")
	}
}

// TestOwnerHashEncodingsDescribeTheSameDigest pins the invariant the two
// encodings exist for: the hex the task store keys a row by, and the base64url a
// task token carries, must be renderings of the same digest. The TypeScript
// original exports one digest and two wrappers for exactly this reason — if the
// separator or the field order ever changed in only one of them, a token's owner
// would stop matching its stored row, silently.
func TestOwnerHashEncodingsDescribeTheSameDigest(t *testing.T) {
	t.Parallel()
	owner := user("https://issuer", "alice")

	fromHex, err := hex.DecodeString(OwnerHash(owner))
	if err != nil {
		t.Fatalf("TaskOwnerHash is not hex: %v", err)
	}
	fromBase64URL, err := base64.RawURLEncoding.DecodeString(taskOwnerHashBase64URL(owner))
	if err != nil {
		t.Fatalf("taskOwnerHashBase64URL is not base64url: %v", err)
	}
	if !bytes.Equal(fromHex, fromBase64URL) {
		t.Fatalf("the two encodings describe different digests: %x vs %x", fromHex, fromBase64URL)
	}

	// And the digest itself is sha256(issuer \0 subject), so changing the separator
	// or the field order cannot pass unnoticed.
	want := sha256.Sum256([]byte("https://issuer\x00alice"))
	if !bytes.Equal(fromHex, want[:]) {
		t.Fatalf("owner digest = %x, want sha256(issuer \\0 subject)", fromHex)
	}
}

// --- tamper rejection ------------------------------------------------------

func TestTokenCodecRejectsTamperedTokens(t *testing.T) {
	codec := New([]string{testKey})
	owner := user("iss", "sub")
	token, err := codec.Encode(sampleRoute(), owner)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("unexpected token shape: %q", token)
	}
	encoded, signature := parts[1], parts[2]

	flip := func(s string) string {
		b := []byte(s)
		if b[0] == 'A' {
			b[0] = 'B'
		} else {
			b[0] = 'A'
		}
		return string(b)
	}

	cases := map[string]string{
		"flipped signature":       "mpt1." + encoded + "." + flip(signature),
		"empty signature":         "mpt1." + encoded + ".",
		"truncated signature":     "mpt1." + encoded + "." + signature[:len(signature)-2],
		"flipped payload":         "mpt1." + flip(encoded) + "." + signature,
		"empty payload":           "mpt1.." + signature,
		"signature of other body": "mpt1." + encoded + "." + signWith(testKey, "different"),
		"wrong key signature":     "mpt1." + encoded + "." + signWith("not-the-key", encoded),
	}
	for name, bad := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := codec.Decode(bad, owner); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Decode(%s) = %v, want ErrInvalidTaskToken", name, err)
			}
		})
	}

	// A token re-signed with a DIFFERENT payload but the original signature must
	// also be rejected (no length-extension / body-swap).
	otherPayload, err := codec.Encode(Route{
		SourceServerID: "victim", DownstreamTaskID: "task-999",
		AuthorizationID: "authz-9", AuditServerID: "victim",
	}, owner)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	otherParts := strings.Split(otherPayload, ".")
	swapped := "mpt1." + otherParts[1] + "." + signature
	if _, err := codec.Decode(swapped, owner); !errors.Is(err, ErrInvalid) {
		t.Fatalf("swapped payload with stale signature = %v, want ErrInvalidTaskToken", err)
	}
}

func TestTokenCodecRejectsMalformedInput(t *testing.T) {
	codec := New([]string{testKey})
	owner := user("iss", "sub")

	cases := map[string]string{
		"empty":               "",
		"whitespace":          "   ",
		"single part":         "mpt1",
		"two parts":           "mpt1.abc",
		"four parts":          "mpt1.a.b.c",
		"wrong prefix":        "mpt2.abc.def",
		"no prefix":           "abc.def.ghi",
		"prefix only":         "mpt1..",
		"non-base64 payload":  "mpt1.!!!not-base64!!!." + signWith(testKey, "!!!not-base64!!!"),
		"newlines in payload": "mpt1.a\nb." + signWith(testKey, "a\nb"),
	}
	for name, bad := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := codec.Decode(bad, owner); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Decode(%q) = %v, want ErrInvalidTaskToken", bad, err)
			}
		})
	}

	// Correctly signed but not JSON.
	encoded := base64.RawURLEncoding.EncodeToString([]byte("not json at all"))
	if _, err := codec.Decode("mpt1."+encoded+"."+signWith(testKey, encoded), owner); !errors.Is(err, ErrInvalid) {
		t.Fatalf("non-JSON payload = %v, want ErrInvalidTaskToken", err)
	}

	// Oversized token is rejected before any parsing.
	huge := "mpt1." + strings.Repeat("A", 17000) + ".sig"
	if _, err := codec.Decode(huge, owner); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversized token = %v, want ErrInvalidTaskToken", err)
	}
}

func TestTokenCodecRejectsSignedButInvalidPayloads(t *testing.T) {
	codec := New([]string{testKey})
	owner := user("iss", "sub")

	mutations := map[string]func(map[string]any){
		"version 0":            func(p map[string]any) { p["version"] = 0 },
		"version 2":            func(p map[string]any) { p["version"] = 2 },
		"version as string":    func(p map[string]any) { p["version"] = "1" },
		"missing version":      func(p map[string]any) { delete(p, "version") },
		"foreign owner":        func(p map[string]any) { p["owner"] = "somebody-else" },
		"missing owner":        func(p map[string]any) { delete(p, "owner") },
		"empty sourceServer":   func(p map[string]any) { p["sourceServerId"] = "" },
		"missing sourceServer": func(p map[string]any) { delete(p, "sourceServerId") },
		"empty taskId":         func(p map[string]any) { p["downstreamTaskId"] = "" },
		"empty authzId":        func(p map[string]any) { p["authorizationId"] = "" },
		"empty auditServerId":  func(p map[string]any) { p["auditServerId"] = "" },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			payload := basePayload(owner)
			mutate(payload)
			token := craftToken(t, testKey, payload)
			if _, err := codec.Decode(token, owner); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Decode with %s = %v, want ErrInvalidTaskToken", name, err)
			}
		})
	}

	// Control: the unmutated payload decodes.
	if _, err := codec.Decode(craftToken(t, testKey, basePayload(owner)), owner); err != nil {
		t.Fatalf("control payload rejected: %v", err)
	}
}

// --- expiry ----------------------------------------------------------------

func TestTokenCodecExpiry(t *testing.T) {
	codec := New([]string{testKey})
	owner := user("iss", "sub")

	past := time.Now().Add(-time.Second).UnixMilli()
	route := sampleRoute()
	route.ExpiresAt = &past
	token, err := codec.Encode(route, owner)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	_, err = codec.Decode(token, owner)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("expired token = %v, want ErrInvalidTaskToken", err)
	}
	if !strings.Contains(err.Error(), "expired") {
		t.Errorf("expired token error = %v, want it to say expired", err)
	}

	future := time.Now().Add(time.Hour).UnixMilli()
	route.ExpiresAt = &future
	token, err = codec.Encode(route, owner)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if _, err := codec.Decode(token, owner); err != nil {
		t.Fatalf("unexpired token rejected: %v", err)
	}

	// Exactly-now is treated as expired (the check is `<=`).
	now := time.Now().UnixMilli()
	route.ExpiresAt = &now
	token, err = codec.Encode(route, owner)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if _, err := codec.Decode(token, owner); !errors.Is(err, ErrInvalid) {
		t.Fatalf("token expiring now = %v, want ErrInvalidTaskToken", err)
	}

	// Absent expiry means no expiry.
	route.ExpiresAt = nil
	token, err = codec.Encode(route, owner)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if _, err := codec.Decode(token, owner); err != nil {
		t.Fatalf("token without expiry rejected: %v", err)
	}
}

// --- key management --------------------------------------------------------

func TestTokenCodecDisabledWhenNoKeys(t *testing.T) {
	for name, codec := range map[string]*Codec{
		"nil keys":   New(nil),
		"empty keys": New([]string{}),
		"blank keys": New([]string{"", "   ", "\t"}),
	} {
		t.Run(name, func(t *testing.T) {
			if codec.Enabled() {
				t.Fatal("Enabled() = true, want false")
			}
			if _, err := codec.Encode(sampleRoute(), user("iss", "sub")); err == nil {
				t.Fatal("Encode succeeded with no signing key")
			}
			if _, err := codec.Decode("mpt1.abc.def", user("iss", "sub")); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Decode = %v, want ErrInvalidTaskToken", err)
			}
		})
	}
}

func TestTokenCodecKeyRotationOverlap(t *testing.T) {
	owner := user("iss", "sub")

	// Old key signs; the rotated codec lists the new key first and keeps the old
	// one for verification overlap.
	oldCodec := New([]string{testKeyPrev})
	token, err := oldCodec.Encode(sampleRoute(), owner)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}

	rotated := New([]string{testKey, testKeyPrev})
	if !rotated.Enabled() {
		t.Fatal("rotated codec should be enabled")
	}
	if _, err := rotated.Decode(token, owner); err != nil {
		t.Fatalf("token signed by the previous key rejected during rotation overlap: %v", err)
	}

	// After dropping the old key, the old token must be rejected.
	afterRotation := New([]string{testKey})
	if _, err := afterRotation.Decode(token, owner); !errors.Is(err, ErrInvalid) {
		t.Fatalf("token signed by a retired key = %v, want ErrInvalidTaskToken", err)
	}

	// The rotated codec signs with the FIRST key.
	newToken, err := rotated.Encode(sampleRoute(), owner)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if _, err := New([]string{testKey}).Decode(newToken, owner); err != nil {
		t.Fatalf("rotated codec did not sign with the first key: %v", err)
	}
}

func TestTokenCodecDeduplicatesAndTrimsKeys(t *testing.T) {
	codec := New([]string{"  " + testKey + "  ", testKey, "", testKey})
	if !codec.Enabled() {
		t.Fatal("Enabled() = false, want true")
	}
	if len(codec.keys) != 1 {
		t.Fatalf("keys = %v, want the single deduplicated key", codec.keys)
	}
	if codec.keys[0] != testKey {
		t.Fatalf("key = %q, want the trimmed %q", codec.keys[0], testKey)
	}

	owner := user("iss", "sub")
	token, err := codec.Encode(sampleRoute(), owner)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	// The trimmed key must be the one that verifies.
	if _, err := New([]string{testKey}).Decode(token, owner); err != nil {
		t.Fatalf("trimmed key did not verify: %v", err)
	}
}

func TestTokenCodecSignatureUsesConstantTimeComparison(t *testing.T) {
	// hmacEqual decodes both sides and uses hmac.Equal. A non-base64 supplied
	// signature must not panic and must be rejected.
	codec := New([]string{testKey})
	owner := user("iss", "sub")
	token, err := codec.Encode(sampleRoute(), owner)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	parts := strings.Split(token, ".")
	bad := "mpt1." + parts[1] + ".%%%not-base64%%%"
	if _, err := codec.Decode(bad, owner); !errors.Is(err, ErrInvalid) {
		t.Fatalf("non-base64 signature = %v, want ErrInvalidTaskToken", err)
	}
}
