package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"maps"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/registry"
	"github.com/mcp-platform/gateway/internal/tasktoken"
	"github.com/mcp-platform/mcptasks"
)

// anyServerSupportsTasks reports whether any server this caller can see declares
// the tasks extension, mirroring the `hasTasks` test in gateway.ts.
func (h *Handler) anyServerSupportsTasks(user *contracts.UserContext, serverID string) bool {
	for _, snap := range h.visibleServers(user, serverID) {
		if supportsTaskExtension(&snap) {
			return true
		}
	}
	return false
}

// supportsTaskExtension reports whether a connected server speaks Tasks V2:
// connected, a modern-era peer, and declaring the extension.
func supportsTaskExtension(snapshot *registry.ServerSnapshot) bool {
	if snapshot == nil || snapshot.Status != registry.StatusConnected || snapshot.Protocol == nil {
		return false
	}
	if snapshot.Protocol.Era != "modern" {
		return false
	}
	return mcptasks.HasServerCapability(snapshot.Protocol.Capabilities) &&
		len(mcptasks.InspectServerCapability(snapshot.Protocol.NegotiatedVersion, snapshot.Protocol.Capabilities)) == 0
}

// clientAcceptsTasks reports whether the caller declared the tasks capability,
// which is what `hasTaskClientCapabilityV2` answers in the Node Gateway.
func (h *Handler) clientAcceptsTasks(params map[string]any) bool {
	if params == nil {
		return false
	}
	return mcptasks.HasClientCapability(params) && len(mcptasks.InspectClientCapability(params)) == 0
}

// issueTask records a freshly created task and returns the result the caller
// receives: the downstream result with the platform's own task id.
//
// A bookkeeping failure does not fail the call — the task exists downstream and
// the opaque id carries everything needed to route a follow-up — but a missing
// token codec or an undeclared capability is a protocol violation and is
// reported, because the caller would otherwise be handed an id it can never use.
func (h *Handler) issueTask(entry *registry.ServerSnapshot, task *contracts.CreateTaskResult, podID string, clientAcceptsTasks bool, user *contracts.UserContext) (map[string]any, string) {
	// A task returned to a caller that never declared the capability is a
	// protocol violation: the caller has no way to poll what it just received,
	// and silently rewriting the id would hide that.
	if !clientAcceptsTasks || !h.tasks.enabled() {
		return nil, "Downstream MCP returned a task without negotiated Tasks support"
	}

	createdAtMs, hasCreatedAt := task.CreatedAtMs, task.HasCreatedAt
	now := time.Now()
	if !hasCreatedAt {
		createdAtMs = now.UnixMilli()
	}
	// The downstream's own ttlMs says how long *its* task lives; without one the
	// platform TTL bounds the row. Either way the record expires.
	expiresAtMs := now.Add(h.tasks.ttl()).UnixMilli()
	if task.TTLMs != nil {
		expiresAtMs = createdAtMs + *task.TTLMs
	}
	expiresAt := expiresAtMs

	recordID := h.taskRecordKey(entry, task, podID, user)
	externalID, err := h.encodeTaskID(entry, task, podID, recordID, expiresAt, user)
	if err != nil {
		return nil, fmt.Sprintf("MCP task routing is not configured: %v", err)
	}

	if h.tasks.Store != nil {
		record := &contracts.TaskRecord{
			TaskID:         recordID,
			SourceServerID: entry.ID,
			PodID:          podID,
			OwnerHash:      tasktoken.OwnerHash(user),
			Status:         task.Status,
			CreatedAt:      time.UnixMilli(createdAtMs).UTC().Format(time.RFC3339Nano),
			UpdatedAt:      now.UTC().Format(time.RFC3339Nano),
			ExpiresAt:      time.UnixMilli(expiresAtMs).UTC().Format(time.RFC3339Nano),
		}
		// The downstream task already exists. Complete its ownership record
		// within an independent budget so a disconnected caller can later list
		// and recover its own task instead of leaving an unowned operation.
		recordCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := h.tasks.Store.Set(recordCtx, record); err != nil {
			// Bookkeeping must not fail a call that succeeded.
			slog.Warn("task record write failed", "server", entry.ID, "task", task.TaskID, "error", err)
		} else if h.tasks.OnChange != nil {
			h.tasks.OnChange()
		}
	}

	return rewriteTaskID(task, externalID), ""
}

// Records from a publication cannot establish ownership in another publication
// or at the source endpoint. Existing opaque tokens continue using their stored
// RecordID; a legacy row without scope proof cannot mint a newly scoped token.
func (h *Handler) taskRecordKey(entry *registry.ServerSnapshot, task *contracts.CreateTaskResult, podID string, user *contracts.UserContext) string {
	key := tasktoken.RecordKey(task.TaskID, podID, task.Generation, task.CreatedAt, user)
	if target := tasktoken.TargetID(entry.Config.ToRouteServerEntry(), podID, entry.Config.CapabilityRevision); target != "" {
		key += ":" + target
	}
	if h.publication != nil {
		scope := sha256.Sum256([]byte(h.publicationGrant()))
		key += ":" + hex.EncodeToString(scope[:])
	}
	return key
}

func (h *Handler) encodeTaskID(entry *registry.ServerSnapshot, task *contracts.CreateTaskResult, podID, recordID string, expiresAt int64, user *contracts.UserContext) (string, error) {
	serverID := entry.ID
	authorizationID, auditServerID := serverID, serverID
	if h.publication != nil {
		authorizationID, auditServerID = h.publicationGrant(), h.publication.id
	}
	return h.tasks.Tokens.Encode(tasktoken.Route{
		SourceServerID: serverID, DownstreamTaskID: task.TaskID,
		AuthorizationID: authorizationID, AuditServerID: auditServerID,
		PodID: podID, RecordID: recordID, Generation: task.Generation, ExpiresAt: &expiresAt,
		TargetID: tasktoken.TargetID(entry.Config.ToRouteServerEntry(), podID, entry.Config.CapabilityRevision),
	}, user)
}

func rewriteTaskID(task *contracts.CreateTaskResult, externalID string) map[string]any {
	rewritten := make(map[string]any, len(task.Result))
	for key, value := range task.Result {
		rewritten[key] = value
	}
	if task.Generation == "v1" {
		nested := maps.Clone(rewritten["task"].(map[string]any))
		nested["taskId"] = externalID
		rewritten["task"] = nested
	} else {
		rewritten["taskId"] = externalID
	}
	return rewritten
}

func supportsTasksV1(snapshot *registry.ServerSnapshot) (mcptasks.ServerTaskCapabilitiesV1, bool) {
	if snapshot == nil || snapshot.Status != registry.StatusConnected || snapshot.Protocol == nil || snapshot.Protocol.NegotiatedVersion != mcptasks.ProtocolVersionV1 {
		return mcptasks.ServerTaskCapabilitiesV1{}, false
	}
	capabilities, err := mcptasks.ReadServerTaskCapabilitiesV1(snapshot.Protocol.Capabilities)
	return capabilities, err == nil && mcptasks.HasTaskToolCallCapabilityV1(capabilities)
}

func (h *Handler) supportsV1TaskCall(entry *registry.ServerSnapshot, params map[string]any) bool {
	capabilities, ok := supportsTasksV1(entry)
	if !ok {
		return false
	}
	for _, tool := range entry.Tools {
		if tool.Name == params["name"] {
			execution, _ := tool.Descriptor["execution"].(map[string]any)
			support, _ := execution["taskSupport"].(string)
			return mcptasks.ShouldCallToolAsTaskV1(capabilities, mcptasks.ToolExecutionV1{TaskSupport: mcptasks.TaskSupport(support)}, true)
		}
	}
	return false
}

// ttl is the platform bound on a task record.
func (o TaskOptions) ttl() time.Duration {
	if o.TTL > 0 {
		return o.TTL
	}
	return contracts.TaskRecordDefaultTTL
}
