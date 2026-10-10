// Package routing implements HMAC-signed task token encoding/decoding.
package routing

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mcp-platform/contracts"
)

// TaskRoute carries the routing information embedded in a signed task token.
type TaskRoute struct {
	SourceServerID   string `json:"sourceServerId"`
	DownstreamTaskID string `json:"downstreamTaskId"`
	AuthorizationID  string `json:"authorizationId"`
	AuditServerID    string `json:"auditServerId"`
	Detail           string `json:"detail,omitempty"`
	PodID            string `json:"podId,omitempty"`
	RecordID         string `json:"recordId,omitempty"`
	Generation       string `json:"generation,omitempty"`
	Kind             string `json:"kind,omitempty"`
	ExpiresAt        *int64 `json:"expiresAt,omitempty"`
}

// RecordKey selects the platform storage key. Old tokens used the downstream ID.
func (r TaskRoute) RecordKey() string {
	if r.RecordID != "" {
		return r.RecordID
	}
	return r.DownstreamTaskID
}

// TaskRecordKey scopes bookkeeping without changing the downstream wire ID or
// the shared table schema. Task lists and repeated creates resolve the same row.
func TaskRecordKey(taskID, podID, generation, createdAt string, user *contracts.UserContext) string {
	data, _ := json.Marshal([]string{taskID, podID, generation, createdAt, TaskOwnerHash(user)})
	digest := sha256.Sum256(data)
	return "mpt-record:" + hex.EncodeToString(digest[:])
}

// ErrInvalidTaskToken is returned when a task token fails validation.
var ErrInvalidTaskToken = errors.New("invalid task ID")

// taskOwnerDigest is sha256(issuer \0 subject): the platform's user key.
//
// Both encodings below derive from this one digest on purpose. The token
// encoding (base64url, compact enough for an opaque id) and the column encoding
// (hex, for a `bytea`) must never drift apart, and hashing the same bytes exactly
// once is the only way to guarantee it — the TypeScript original says the same
// where it exports a single `taskOwnerHash` returning a Buffer, with the two
// renderings as thin wrappers.
func taskOwnerDigest(user *contracts.UserContext) [sha256.Size]byte {
	subject := make([]byte, 0, len(user.Issuer)+1+len(user.Subject))
	subject = append(subject, user.Issuer...)
	subject = append(subject, 0)
	subject = append(subject, user.Subject...)
	return sha256.Sum256(subject)
}

// TaskOwnerHash computes the hex owner hash the task store keys a row by.
func TaskOwnerHash(user *contracts.UserContext) string {
	digest := taskOwnerDigest(user)
	return hex.EncodeToString(digest[:])
}

// taskOwnerHashBase64URL computes the base64url owner key a task token carries.
func taskOwnerHashBase64URL(user *contracts.UserContext) string {
	digest := taskOwnerDigest(user)
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

// TokenCodec encodes and decodes signed task tokens.
type TokenCodec struct {
	keys []string
}

// NewTokenCodec creates a codec with the given signing keys.
// The first key signs; all keys verify (for rotation overlap).
func NewTokenCodec(keys []string) *TokenCodec {
	seen := make(map[string]bool)
	var deduped []string
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if k != "" && !seen[k] {
			seen[k] = true
			deduped = append(deduped, k)
		}
	}
	return &TokenCodec{keys: deduped}
}

// Enabled reports whether any signing key is configured.
func (c *TokenCodec) Enabled() bool {
	return len(c.keys) > 0
}

type tokenPayload struct {
	Version          int    `json:"version"`
	Owner            string `json:"owner"`
	SourceServerID   string `json:"sourceServerId"`
	DownstreamTaskID string `json:"downstreamTaskId"`
	AuthorizationID  string `json:"authorizationId"`
	AuditServerID    string `json:"auditServerId"`
	Detail           string `json:"detail,omitempty"`
	PodID            string `json:"podId,omitempty"`
	RecordID         string `json:"recordId,omitempty"`
	Generation       string `json:"generation,omitempty"`
	Kind             string `json:"kind,omitempty"`
	ExpiresAt        *int64 `json:"expiresAt,omitempty"`
}

// Encode produces a signed task token: mpt1.<base64url-payload>.<hmac-signature>
func (c *TokenCodec) Encode(route TaskRoute, user *contracts.UserContext) (string, error) {
	if len(c.keys) == 0 {
		return "", errors.New("task routing is not configured")
	}
	payload := tokenPayload{
		Version:          1,
		Owner:            taskOwnerHashBase64URL(user),
		SourceServerID:   route.SourceServerID,
		DownstreamTaskID: route.DownstreamTaskID,
		AuthorizationID:  route.AuthorizationID,
		AuditServerID:    route.AuditServerID,
		Detail:           route.Detail,
		PodID:            route.PodID,
		RecordID:         route.RecordID,
		Generation:       route.Generation,
		Kind:             route.Kind,
		ExpiresAt:        route.ExpiresAt,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(data)
	sig := sign(c.keys[0], encoded)
	return fmt.Sprintf("mpt1.%s.%s", encoded, sig), nil
}

// Decode verifies and extracts the route from a task token.
func (c *TokenCodec) Decode(token string, user *contracts.UserContext) (*TaskRoute, error) {
	if len(c.keys) == 0 || len(token) > 16384 {
		return nil, ErrInvalidTaskToken
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != "mpt1" {
		return nil, ErrInvalidTaskToken
	}
	encoded, supplied := parts[1], parts[2]

	// Verify signature against any known key.
	valid := false
	for _, key := range c.keys {
		if hmacEqual(supplied, sign(key, encoded)) {
			valid = true
			break
		}
	}
	if !valid {
		return nil, ErrInvalidTaskToken
	}

	// Decode payload.
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return nil, ErrInvalidTaskToken
	}
	var payload tokenPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, ErrInvalidTaskToken
	}

	// Validate fields.
	if payload.Version != 1 || payload.Owner != taskOwnerHashBase64URL(user) {
		return nil, ErrInvalidTaskToken
	}
	if payload.Generation != "" && payload.Generation != "v1" && payload.Generation != "v2" {
		return nil, ErrInvalidTaskToken
	}
	if payload.Kind != "" && payload.Kind != "list" {
		return nil, ErrInvalidTaskToken
	}
	if payload.SourceServerID == "" || payload.DownstreamTaskID == "" ||
		payload.AuthorizationID == "" || payload.AuditServerID == "" {
		return nil, ErrInvalidTaskToken
	}
	if payload.ExpiresAt != nil && *payload.ExpiresAt <= time.Now().UnixMilli() {
		return nil, fmt.Errorf("%w: expired", ErrInvalidTaskToken)
	}

	return &TaskRoute{
		SourceServerID:   payload.SourceServerID,
		DownstreamTaskID: payload.DownstreamTaskID,
		AuthorizationID:  payload.AuthorizationID,
		AuditServerID:    payload.AuditServerID,
		Detail:           payload.Detail,
		PodID:            payload.PodID,
		RecordID:         payload.RecordID,
		Generation:       payload.Generation,
		Kind:             payload.Kind,
		ExpiresAt:        payload.ExpiresAt,
	}, nil
}

func sign(secret, encoded string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("mcp-platform-task-v1\n"))
	mac.Write([]byte(encoded))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func hmacEqual(a, b string) bool {
	ab, _ := base64.RawURLEncoding.DecodeString(a)
	bb, _ := base64.RawURLEncoding.DecodeString(b)
	return hmac.Equal(ab, bb)
}
