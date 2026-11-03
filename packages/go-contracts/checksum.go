package contracts

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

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
		if id == "_apps" {
			return fmt.Errorf("not a routes document: server ID %q is reserved for the MCP Apps sandbox proxy", id)
		}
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
