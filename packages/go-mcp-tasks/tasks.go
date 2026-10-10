// Package mcptasks implements the server-side wire contract and declaration
// checks for the stable 2026-07-28 MCP Tasks extension. Core MCP transport is
// supplied by the official Go MCP SDK.
package mcptasks

import (
	"time"

	"github.com/mcp-platform/mcptasks/internal/taskwire"
)

const (
	SpecVersion               = "2026-07-28"
	ExtensionID               = taskwire.ExtensionID
	ClientCapabilitiesMetaKey = taskwire.ClientCapabilitiesMetaKey
	MethodGet                 = "tasks/get"
	MethodUpdate              = "tasks/update"
	MethodCancel              = "tasks/cancel"
	NotificationMethod        = "notifications/tasks"
	MissingCapabilityCode     = -32021
)

type Severity string

const (
	Error   Severity = "error"
	Warning Severity = "warning"
)

type Issue struct {
	Code     string
	Severity Severity
	Message  string
}

// ServerCapability is the settings object used in capabilities.extensions.
func ServerCapability() map[string]any { return map[string]any{} }

// ClientCapabilities is the capabilities value used in per-request _meta.
func ClientCapabilities() map[string]any {
	return map[string]any{"extensions": map[string]any{ExtensionID: ServerCapability()}}
}

// HasServerCapability recognizes the official Tasks V2 capability envelope.
// Malformed declarations never enable task behavior.
func HasServerCapability(capabilities map[string]any) bool {
	return taskwire.HasServerCapability(capabilities)
}

// DeclaresServerCapability checks presence for diagnostics only. Use
// HasServerCapability to decide whether Tasks execution is supported.
func DeclaresServerCapability(capabilities map[string]any) bool {
	extensions, _ := capabilities["extensions"].(map[string]any)
	_, present := extensions[ExtensionID]
	return present
}

// HasClientCapability checks the Tasks opt-in on this individual request.
func HasClientCapability(params any) bool {
	return taskwire.HasClientCapability(params)
}

// InspectServerCapability checks a server/discover declaration. Tasks V2 only
// applies to the 2026-07-28 stateless protocol and later revisions.
func InspectServerCapability(protocolVersion string, capabilities map[string]any) []Issue {
	extensions, _ := capabilities["extensions"].(map[string]any)
	if _, present := extensions[ExtensionID]; !present {
		return nil
	}
	var issues []Issue
	version, err := time.Parse(time.DateOnly, protocolVersion)
	minimum, _ := time.Parse(time.DateOnly, SpecVersion)
	if err != nil || version.Before(minimum) {
		issues = append(issues, Issue{"version", Error, "Tasks V2 requires MCP 2026-07-28 or later"})
	}
	if !HasServerCapability(capabilities) {
		issues = append(issues, Issue{"server-capability", Error, "Tasks extension settings must be an empty object and extension values must be JSON"})
	}
	return issues
}

// InspectClientCapability diagnoses a malformed request-local declaration even
// when HasClientCapability correctly rejects it.
func InspectClientCapability(params any) []Issue {
	object, _ := params.(map[string]any)
	meta, _ := object["_meta"].(map[string]any)
	capabilities, _ := meta[ClientCapabilitiesMetaKey].(map[string]any)
	extensions, _ := capabilities["extensions"].(map[string]any)
	if _, present := extensions[ExtensionID]; present && !HasClientCapability(params) {
		return []Issue{{"client-capability", Error, "request Tasks extension settings must be an empty object"}}
	}
	return nil
}

// WithCapability copies params and merges the per-request Tasks opt-in.
func WithCapability(params map[string]any) map[string]any {
	return taskwire.WithCapability(params)
}

// MissingCapabilityErrorData is the required JSON-RPC error data for a client
// that did not opt in to Tasks on the request being handled.
func MissingCapabilityErrorData() map[string]any {
	return map[string]any{"requiredCapabilities": ClientCapabilities()}
}
