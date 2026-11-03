// Package contracts defines the types the Gateway and the Manager share.
//
// Both services are Go and import this module, so a wire shape (the Gateway
// control snapshot, the Manager HTTP API the Console reads, the platform's
// PostgreSQL schema) is declared once. The JSON names are the wire contract and
// match the TypeScript implementation this platform replaced, so rows, snapshots
// and Console payloads written before the rewrite still decode.
package contracts

import (
	"encoding/json"
	"time"

	"github.com/mcp-platform/mcptasks"
)

// --- Identity ---

// UserContext represents an authenticated platform user.
type UserContext struct {
	Subject            string         `json:"subject"`
	Username           string         `json:"username,omitempty"`
	Email              string         `json:"email,omitempty"`
	TenantID           string         `json:"tenantId,omitempty"`
	WecomDepartmentIDs []int          `json:"wecom_department_ids,omitempty"`
	DepartmentID       *int           `json:"departmentId,omitempty"`
	DepartmentName     string         `json:"departmentName,omitempty"`
	Groups             []string       `json:"groups"`
	Roles              []string       `json:"roles"`
	Issuer             string         `json:"issuer"`
	Audience           []string       `json:"audience"`
	ExpiresAt          *int64         `json:"expiresAt,omitempty"`
	Claims             map[string]any `json:"claims,omitempty"`
}

// ClaimMapping maps JWT claims to UserContext fields.
type ClaimMapping struct {
	Username   string                  `json:"username"`
	Email      string                  `json:"email"`
	TenantID   string                  `json:"tenantId"`
	Groups     string                  `json:"groups"`
	Roles      string                  `json:"roles"`
	Department *DepartmentClaimMapping `json:"department,omitempty"`
}

// DepartmentClaimMapping configures department resolution from JWT claims.
type DepartmentClaimMapping struct {
	Source      string `json:"source"`
	Strategy    string `json:"strategy,omitempty"`
	PriorityIDs []int  `json:"priorityIds,omitempty"`
	OnNoMatch   string `json:"onNoMatch,omitempty"`
}

// AccessGrant defines who can do what.
type AccessGrant struct {
	SubjectType string   `json:"subjectType"` // "authenticated", "user", "group", "role"
	SubjectID   string   `json:"subjectId"`
	ServerID    string   `json:"serverId"`
	Actions     []string `json:"actions"` // "discover", "call", "manage"
}

// --- Gateway Control ---

const (
	GatewayControlAPIVersion = "mcp-platform.io/gateway-control/v1"
	GatewaySnapshotKind      = "GatewaySnapshot"
)

// RoutesDocument is the desired data-plane state published by the Manager.
type RoutesDocument struct {
	Version      int                         `json:"version"`
	GeneratedAt  string                      `json:"generatedAt"`
	Grants       []AccessGrant               `json:"grants"`
	ClaimMapping ClaimMapping                `json:"claimMapping"`
	Servers      map[string]RouteServerEntry `json:"servers"`
	// Publications is always emitted, even when empty: the TypeScript
	// createRoutesDocument() writes `publications: {}` unconditionally, and the
	// routes checksum covers the emitted JSON.
	Publications map[string]RouteToolPublication `json:"publications"`
}

// RouteServerEntry describes one MCP server for the data plane.
type RouteServerEntry struct {
	DisplayName        string                    `json:"displayName"`
	URL                string                    `json:"url,omitempty"`
	Pods               []RoutePodEntry           `json:"pods,omitempty"`
	Transport          string                    `json:"transport"`
	Expose             bool                      `json:"expose"`
	Headers            map[string]string         `json:"headers,omitempty"`
	Authentication     *DownstreamAuthentication `json:"authentication,omitempty"`
	CapabilityRevision string                    `json:"capabilityRevision,omitempty"`
	Autoscaling        *AutoscalingInfo          `json:"autoscaling,omitempty"`
}

// RoutePodEntry is one runtime replica.
type RoutePodEntry struct {
	PodID  string       `json:"podId"`
	URL    string       `json:"url"`
	Status McpPodStatus `json:"status,omitempty"`
}

// AutoscalingInfo carries HPA-relevant facts.
type AutoscalingInfo struct {
	TargetActiveTasksPerReplica *float64 `json:"targetActiveTasksPerReplica,omitempty"`
}

// RouteToolPublication is an immutable tool selection at /mcp/publish/:id.
type RouteToolPublication struct {
	DisplayName string                   `json:"displayName"`
	Revision    int                      `json:"revision"`
	Tools       []ToolPublicationBinding `json:"tools"`
}

// ToolPublicationBinding maps an exposed tool name to its source.
// Title and Description are presentation-only overrides owned by the Manager;
// the data plane ignores them.
type ToolPublicationBinding struct {
	ExposedName      string `json:"exposedName"`
	SourceServerID   string `json:"sourceServerId"`
	SourceToolName   string `json:"sourceToolName"`
	Title            string `json:"title,omitempty"`
	Description      string `json:"description,omitempty"`
	DescriptorSHA256 string `json:"descriptorSha256"`
	Descriptor       any    `json:"descriptor"`
}

// GatewaySnapshot is the versioned wire envelope.
type GatewaySnapshot struct {
	APIVersion     string         `json:"apiVersion"`
	Kind           string         `json:"kind"`
	Revision       int64          `json:"revision"`
	Document       RoutesDocument `json:"document"`
	ChecksumSHA256 string         `json:"checksumSha256"`

	// documentJSON is the document exactly as it arrived on the wire, kept only
	// so the checksum can be verified over the received value. See
	// ValidateReceivedSnapshot: the checksum is defined by the TypeScript Manager
	// over the parsed JSON (stableJson of the document object), so an explicit
	// null or a field this Go struct has no field for still contributes. Once the
	// wire bytes verify, the snapshot is rebased onto the typed document and the
	// bytes are dropped, so everything downstream describes one value.
	documentJSON json.RawMessage
}

// WireDocument returns the document bytes this snapshot was decoded from, or nil
// for a snapshot that was built in Go.
func (s *GatewaySnapshot) WireDocument() json.RawMessage {
	return s.documentJSON
}

// UnmarshalJSON decodes the envelope and keeps the document's raw bytes.
//
// The outer Document field shadows the embedded alias's same-named field, so
// the raw value is captured first and the typed document is decoded separately:
// a malformed document is still reported as an error by the same call.
func (s *GatewaySnapshot) UnmarshalJSON(data []byte) error {
	type envelopeAlias GatewaySnapshot
	var decoded struct {
		envelopeAlias
		Document json.RawMessage `json:"document"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*s = GatewaySnapshot(decoded.envelopeAlias)
	s.documentJSON = decoded.Document
	if len(decoded.Document) == 0 {
		return nil
	}
	return json.Unmarshal(decoded.Document, &s.Document)
}

// RoutablePods returns pods that may receive new work.
func RoutablePods(entry *RouteServerEntry) []RoutePodEntry {
	var result []RoutePodEntry
	for _, pod := range entry.Pods {
		if pod.Status == "" || pod.Status == "ready" {
			result = append(result, pod)
		}
	}
	return result
}

// --- Audit ---

// AuditEvent records one platform action.
type AuditEvent struct {
	Timestamp string `json:"timestamp"`
	RequestID string `json:"requestId,omitempty"`
	// Source is the origin service that emitted the event ("manager" or
	// "gateway"). The audit store fills it in when the caller left it empty, and
	// it is preserved verbatim in the JSONB payload.
	Source         string               `json:"source,omitempty"`
	Subject        string               `json:"subject"`
	Username       string               `json:"username,omitempty"`
	Action         string               `json:"action"`
	ServerID       string               `json:"serverId,omitempty"`
	Target         string               `json:"target,omitempty"`
	Detail         string               `json:"detail,omitempty"`
	Allowed        bool                 `json:"allowed"`
	DurationMs     *int64               `json:"durationMs,omitempty"`
	Error          string               `json:"error,omitempty"`
	Request        *AuditRequestInfo    `json:"request,omitempty"`
	Authentication *AuthenticationAudit `json:"authentication,omitempty"`
}

// Audit source values, matching the `source` column the TypeScript
// implementation stamps on every row.
const (
	AuditSourceManager = "manager"
	AuditSourceGateway = "gateway"
)

// AuditRequestInfo captures HTTP request metadata for audit.
type AuditRequestInfo struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Headers map[string]string `json:"headers,omitempty"`
}

// AuthenticationAudit records how a request was authenticated.
type AuthenticationAudit struct {
	Mode                        string `json:"mode"`
	AuthorizationPresent        bool   `json:"authorizationPresent"`
	BearerTokenPresent          bool   `json:"bearerTokenPresent"`
	Result                      string `json:"result"` // "accepted" or "rejected"
	SignatureVerifiedByPlatform bool   `json:"signatureVerifiedByPlatform"`
}

// --- Task Records ---

const (
	TaskRecordDefaultTable  = "mcp_platform.task_record"
	TaskRecordDefaultTTL    = time.Hour
	TaskStatusWorking       = string(mcptasks.StatusWorking)
	TaskStatusInputRequired = string(mcptasks.StatusInputRequired)
	TaskStatusCompleted     = string(mcptasks.StatusCompleted)
	TaskStatusFailed        = string(mcptasks.StatusFailed)
	// TaskStatusCancelled is the Tasks extension spelling
	// (`io.modelcontextprotocol/tasks`, SEP-2663, status list
	// working/input_required/completed/failed/cancelled). The platform used to
	// write the American "canceled", which no conformant peer sends; see
	// TaskStatusLegacyCanceled.
	TaskStatusCancelled = string(mcptasks.StatusCancelled)
	// TaskStatusLegacyCanceled is the pre-alignment spelling this platform wrote
	// and documented in the old Tasks guide. It is still accepted *from* a peer
	// and normalized to TaskStatusCancelled before it reaches the store or a
	// response, so an integration built against the older guide keeps working.
	// The platform never emits it.
	TaskStatusLegacyCanceled = "canceled"
)

// TaskRecord persists task state across replicas.
type TaskRecord struct {
	// TaskID is the platform storage key; a signed task route retains the
	// downstream wire ID separately. Older rows used that wire ID directly.
	TaskID         string `json:"taskId"`
	SourceServerID string `json:"sourceServerId"`
	PodID          string `json:"podId,omitempty"`
	OwnerHash      string `json:"ownerHash"`
	Status         string `json:"status"`
	CreatedAt      string `json:"createdAt"`
	UpdatedAt      string `json:"updatedAt"`
	ExpiresAt      string `json:"expiresAt"`
	Error          string `json:"error,omitempty"`
	Result         any    `json:"result,omitempty"`
}

// IsTerminalTaskStatus reports whether a task has finished.
//
// The status is normalized first so a row written before the spelling alignment
// (TaskStatusLegacyCanceled) is still recognized as terminal: otherwise a task
// cancelled by an older build would silently go back to being polled downstream
// instead of being answered from the store.
func IsTerminalTaskStatus(status string) bool {
	return mcptasks.Status(NormalizeTaskStatus(status)).Terminal()
}

func IsActiveTaskStatus(status string) bool { return mcptasks.Status(status).Active() }

// --- Learned Resources ---

const (
	// LearnedResourceDefaultTTL mirrors LEARNED_RESOURCE_DEFAULT_TTL_MS in the
	// TypeScript contracts (15 minutes), and doubles as the clamp applied to a
	// pushed TTL.
	LearnedResourceDefaultTTL = 15 * time.Minute
	LearnedResourceMaxPush    = 64
)

// LearnedResourceEntry records ownership of a dynamic resource URI.
type LearnedResourceEntry struct {
	Key      string `json:"key"`
	ServerID string `json:"serverId"`
	PodID    string `json:"podId,omitempty"`
	TargetID string `json:"targetId,omitempty"`
	TTLMS    int64  `json:"ttlMs"`
}

// LearnedResourceOwner binds generated content to its producing runtime. Empty
// TargetID identifies a legacy server-only record, never an inferred replica.
type LearnedResourceOwner struct {
	ServerID string `json:"serverId"`
	PodID    string `json:"podId,omitempty"`
	TargetID string `json:"targetId,omitempty"`
}

// LearnedResourcePush is the POST body for /internal/learned-resources.
type LearnedResourcePush struct {
	Entries []LearnedResourceEntry `json:"entries"`
}

// LearnedResourceLookup is the GET response for /internal/learned-resources.
type LearnedResourceLookup struct {
	ServerIDs []string               `json:"serverIds"`
	Owners    []LearnedResourceOwner `json:"owners"`
}
