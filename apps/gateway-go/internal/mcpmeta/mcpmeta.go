// Package mcpmeta builds the `_meta` envelope the platform injects into every
// downstream request.
//
// It mirrors `withUserContext` in packages/mcp-user-context, which the Node
// Gateway's forwarding paths all share (gateway.ts, node.ts). Two Go copies had
// drifted from it: the identity keys were hard-coded in three places, one copy
// edited the caller's map in place, and neither dropped the caller's raw token
// claims — so the Gateway forwarded the whole JWT payload to every downstream MCP
// where the Node Gateway forwards `{...user, claims: {}}`.
package mcpmeta

import "github.com/mcp-platform/contracts"

// Reserved `_meta` keys, from packages/mcp-user-context/src/index.ts.
const (
	// UserContextKey carries the platform-resolved identity of the caller.
	UserContextKey = "com.mcp-platform/user-context"
	// RequestIDKey carries the request id the platform audit log uses.
	RequestIDKey = "com.mcp-platform/request-id"
)

// DownstreamParams returns a copy of params with the caller's identity injected
// into `_meta`, leaving the caller's map untouched.
//
// It is the Go half of `{ ...params, _meta: withUserContext(params._meta, user,
// requestId) }`: entries the client already sent under `_meta` are preserved, the
// reserved keys replace whatever the client put there, and the user's raw claims
// are dropped. (The Node Gateway sends `claims: {}` explicitly; Go's `omitempty`
// then omits the empty map, which downstream readers — `readUserContext` — do not
// depend on.)
func DownstreamParams(params map[string]any, user *contracts.UserContext, requestID string) map[string]any {
	copied := make(map[string]any, len(params)+1)
	for key, value := range params {
		copied[key] = value
	}

	existing, _ := params["_meta"].(map[string]any)
	meta := make(map[string]any, len(existing)+2)
	for key, value := range existing {
		meta[key] = value
	}
	identity := *user
	identity.Claims = map[string]any{}
	meta[UserContextKey] = identity
	meta[RequestIDKey] = requestID
	copied["_meta"] = meta
	return copied
}
