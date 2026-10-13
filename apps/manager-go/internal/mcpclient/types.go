// Package mcpclient adapts the official MCP Go SDK transport for the Manager.
//
// The Manager never connects to a downstream MCP server directly. Every request
// goes to the Go Gateway's Streamable HTTP MCP endpoint — either the aggregate
// route (/mcp) or a per-server route (/mcp/{serverId}) — authenticating with an
// optional bearer token passed through [Options].Headers.
//
// The transport is Streamable HTTP: every JSON-RPC request is an HTTP POST with
// Content-Type: application/json and Accept: application/json,
// text/event-stream. A response is either a single JSON-RPC object
// (application/json) or an SSE stream (text/event-stream) whose frames are read
// until the one carrying the request id is found.
package mcpclient

import (
	"encoding/json"
	"net/http"
	"time"
)

// Tool describes a tool advertised by an MCP server.
type Tool struct {
	Name         string         `json:"name"`
	Title        string         `json:"title,omitempty"`
	Description  string         `json:"description,omitempty"`
	InputSchema  map[string]any `json:"inputSchema,omitempty"`
	OutputSchema map[string]any `json:"outputSchema,omitempty"`
	Annotations  map[string]any `json:"annotations,omitempty"`
	Meta         map[string]any `json:"_meta,omitempty"`
	// descriptor retains unknown fields and optional-field presence for stable
	// publication hashes, while the typed fields remain available to callers.
	descriptor       map[string]json.RawMessage
	descriptorValues map[string]json.RawMessage
}

// Resource describes a resource advertised by an MCP server.
type Resource struct {
	URI         string         `json:"uri"`
	Name        string         `json:"name,omitempty"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description,omitempty"`
	MimeType    string         `json:"mimeType,omitempty"`
	Meta        map[string]any `json:"_meta,omitempty"`
}

// ResourceTemplate describes a parameterized MCP resource.
type ResourceTemplate struct {
	URITemplate string           `json:"uriTemplate"`
	Name        string           `json:"name"`
	Title       string           `json:"title,omitempty"`
	Description string           `json:"description,omitempty"`
	MimeType    string           `json:"mimeType,omitempty"`
	Icons       []map[string]any `json:"icons,omitempty"`
	Annotations map[string]any   `json:"annotations,omitempty"`
	Meta        map[string]any   `json:"_meta,omitempty"`
}

// PromptArgument describes one argument accepted by a prompt.
type PromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// Prompt describes a prompt advertised by an MCP server.
type Prompt struct {
	Name        string           `json:"name"`
	Title       string           `json:"title,omitempty"`
	Description string           `json:"description,omitempty"`
	Arguments   []PromptArgument `json:"arguments,omitempty"`
}

// ServerInfo identifies the MCP server on the other end of the connection.
type ServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Title   string `json:"title,omitempty"`
}

// CacheHint carries an MCP list-result cache hint.
type CacheHint struct {
	// TTLMs is the server-suggested time to live in milliseconds, when given.
	TTLMs *int64
	// CacheScope is "public" or "private" when the server suggests one.
	CacheScope string
}

// ListResult is one aggregated capability list plus its cache hint.
type ListResult[T any] struct {
	// Items holds every item from every page. It is never nil: a server that
	// does not advertise the capability yields an empty slice.
	Items []T
	// Cache is nil when the server supplied neither ttlMs nor cacheScope.
	Cache *CacheHint
}

// Options configures [Connect].
type Options struct {
	// Capabilities are the client capabilities actually implemented by the host.
	// Extension entries are sent unchanged. Nil advertises no capabilities;
	// the transport never claims Apps, Tasks, sampling or elicitation implicitly.
	Capabilities map[string]any
	// ClientName and ClientVersion are reported in the initialize handshake.
	ClientName    string
	ClientVersion string
	// Headers are added to every request (e.g. Authorization, X-Request-ID).
	Headers map[string]string
	// Timeout bounds a single request. Zero means 30s.
	Timeout time.Duration
	// HTTPClient overrides the default client (tests).
	HTTPClient *http.Client
}
