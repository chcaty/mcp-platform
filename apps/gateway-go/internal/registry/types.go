package registry

import (
	"strings"

	"github.com/mcp-platform/contracts"
)

// ServerStatus describes the connection state of a downstream MCP server.
type ServerStatus string

const (
	StatusConnected ServerStatus = "connected"
	StatusError     ServerStatus = "error"
	StatusDisabled  ServerStatus = "disabled"
)

// Protocol framing constants. `modernProtocolVersion` is the lowest negotiated
// version that counts as the modern era; protocol versions are ISO-8601 dates,
// so the comparison is lexicographic. The Gateway prefers the modern version
// and falls back to `legacyProtocolVersion` for older downstream servers.
const (
	legacyProtocolVersion = "2025-11-25"
	modernProtocolVersion = "2026-07-28"
	eraModern             = "modern"
	eraLegacy             = "legacy"
)

// ConnectionStatus is one replica's connection state: the advertised pod states
// (contracts.McpPodStatus) plus "error", which a replica the Gateway could not
// reach or initialize takes.
//
// The two questions the code asks of it are named below, because comparing the
// literals at each site read as two contradictory predicates: "can this replica
// take new work" excludes a retiring one, while "is this connection still alive"
// does not.
type ConnectionStatus string

const (
	ConnectionReady       ConnectionStatus = "ready"
	ConnectionDraining    ConnectionStatus = "draining"
	ConnectionTerminating ConnectionStatus = "terminating"
	ConnectionError       ConnectionStatus = "error"
)

// Routable reports whether the replica may take new work. A draining or
// terminating replica is alive but retiring, so it is not routable; an empty
// status is a connection built without a probe (the default connection and test
// fixtures).
func (s ConnectionStatus) Routable() bool { return s == ConnectionReady || s == "" }

// Alive reports whether the connection has not failed. It is the weaker question
// used when deciding whether a server still holds any working replica.
func (s ConnectionStatus) Alive() bool { return s != ConnectionError }

// PodConnection tracks one replica's live connection.
type PodConnection struct {
	PodID  string
	URL    string
	Status ConnectionStatus
}

// ServerSnapshot is the live view of one registered MCP server.
type ServerSnapshot struct {
	ID                string
	Config            RouteConfig
	Status            ServerStatus
	Error             string
	Tools             []Tool
	Resources         []Resource
	ResourceTemplates []ResourceTemplate
	Prompts           []Prompt
	Pods              []PodConnection
	// Protocol is what the downstream declared during discovery or initialization: the
	// negotiated version, its capabilities and whether it is a modern-era peer.
	// Tasks routing and the modern request framing both read it, and the Node
	// Gateway has always recorded it (registry.ts `entry.protocol`).
	Protocol *contracts.McpProtocolDiagnostics `json:"protocol,omitempty"`
	// Autoscaling is the published HPA target. Admission sizes its per-replica
	// ceiling from it, so the limit an operator set on the HPA is the same limit
	// the Gateway enforces.
	Autoscaling *contracts.AutoscalingInfo `json:"autoscaling,omitempty"`
}

// RouteConfig mirrors the route entry from the snapshot document.
type RouteConfig struct {
	DisplayName        string
	URL                string
	Pods               []contracts.RoutePodEntry
	Transport          string
	Expose             bool
	Headers            map[string]string
	Authentication     *contracts.DownstreamAuthentication
	CapabilityRevision string
	Autoscaling        *contracts.AutoscalingInfo
	Enabled            bool
}

// DownloadOrigin returns the address a download link is resolved and fetched
// against: the server's service-level URL, or the first replica that is not in
// error.
//
// Deliberately not a pod URL when a service URL exists: a file link must stay
// valid after the replica that produced it goes away, and the Service still
// load-balances the fetch (mirrors downloadOrigin in download-proxy.ts).
func (s *ServerSnapshot) DownloadOrigin() string {
	if strings.TrimSpace(s.Config.URL) != "" {
		return s.Config.URL
	}
	for _, pod := range s.Pods {
		if pod.Status != "error" && strings.TrimSpace(pod.URL) != "" {
			return pod.URL
		}
	}
	return ""
}

// ToRouteServerEntry converts a RouteConfig back to the contracts type for
// downstream credential resolution.
//
// Every field that carries credentials must be copied here: a dropped field is
// a silently unauthenticated downstream, not a compile error.
func (c RouteConfig) ToRouteServerEntry() contracts.RouteServerEntry {
	return contracts.RouteServerEntry{
		DisplayName:    c.DisplayName,
		URL:            c.URL,
		Pods:           c.Pods,
		Transport:      c.Transport,
		Expose:         c.Expose,
		Headers:        c.Headers,
		Authentication: c.Authentication,
	}
}

// Tool represents an MCP tool descriptor.
type Tool struct {
	// Descriptor retains the full source JSON for publication drift checks.
	Descriptor  map[string]any `json:"-"`
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"inputSchema"`
	Meta        map[string]any `json:"_meta,omitempty"`
}

// Resource represents an MCP resource descriptor.
type Resource struct {
	// Descriptor retains the full source JSON: MCP declares more members than
	// the Gateway routes on (title, description, size, annotations, _meta), and
	// `resources/list` has to hand them back to the caller unchanged.
	Descriptor map[string]any `json:"-"`
	URI        string         `json:"uri"`
	Name       string         `json:"name,omitempty"`
	MimeType   string         `json:"mimeType,omitempty"`
}

// ResourceTemplate retains a downstream RFC 6570 resource declaration.
type ResourceTemplate struct {
	Descriptor  map[string]any `json:"-"`
	URITemplate string         `json:"uriTemplate"`
	Name        string         `json:"name,omitempty"`
	MimeType    string         `json:"mimeType,omitempty"`
}

// Prompt represents an MCP prompt descriptor.
type Prompt struct {
	// Descriptor retains the full source JSON for the same reason as Resource:
	// `arguments` is what a client renders the prompt's form from, and the
	// Gateway does not route on it.
	Descriptor  map[string]any `json:"-"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
}
