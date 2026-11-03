package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/mcpapps"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// protocolSnapshot returns the recorded handshake result, if any.
func (c *podConn) protocolSnapshot() *contracts.McpProtocolDiagnostics {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.protocol
}

// parseHandshakeResult preserves the SDK's raw extension capability map.
func parseHandshakeResult(body []byte) (*contracts.McpProtocolDiagnostics, error) {
	var result map[string]any
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("parse initialize result: %w", err)
	}
	if result == nil {
		return nil, errors.New("initialize result is not an object")
	}
	negotiated, _ := result["protocolVersion"].(string)
	if !slices.Contains(mcp.SupportedProtocolVersions(), negotiated) {
		return nil, fmt.Errorf("unsupported MCP protocol version %q", negotiated)
	}
	capabilities, _ := result["capabilities"].(map[string]any)
	serverInfo, _ := result["serverInfo"].(map[string]any)
	instructions, _ := result["instructions"].(string)
	if capabilities == nil {
		capabilities = map[string]any{}
	}
	return &contracts.McpProtocolDiagnostics{
		NegotiatedVersion: negotiated, Era: eraForVersion(negotiated), ServerInfo: serverInfo,
		Instructions: instructions, Capabilities: capabilities, Cache: map[string]contracts.McpCacheHint{},
		ConnectedAt: time.Now().UTC().Format(time.RFC3339),
	}, nil
}

// eraForVersion reports "modern" for a version at or above the modern era.
// Protocol versions are ISO-8601 dates, so they compare lexicographically.
func eraForVersion(version string) string {
	if version >= modernProtocolVersion {
		return eraModern
	}
	return eraLegacy
}

func (r *Registry) newPodConn(podID, url string, status ConnectionStatus) *podConn {
	if status == "" {
		status = ConnectionReady
	}
	conn := &podConn{
		podID:  podID,
		url:    url,
		status: status,
		client: &http.Client{
			Transport:     r.transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			// Keep the client-level bound in step with MCP_REQUEST_TIMEOUT_MS:
			// exchange also sets a context deadline, but a hard-coded client
			// timeout would keep cutting a call short after an operator raises
			// the knob.
			Timeout: r.requestTimeoutOrDefault(),
		},
	}
	conn.owners.Store(1)
	return conn
}

func (r *Registry) initializeMCP(ctx context.Context, conn *podConn, config RouteConfig) (err error) {
	conn.mu.Lock()
	conn.protocol = nil
	conn.recoveryErr = nil
	conn.mu.Unlock()
	defer func() {
		if err == nil {
			return
		}
		// A server may allocate a session before the handshake or initialized
		// notification fails. Do not leak it or let a later request reuse it.
		cleanup, cancel := context.WithTimeout(context.Background(), sessionCleanupTimeout)
		defer cancel()
		if cleanupErr := conn.deleteSession(cleanup, config); cleanupErr != nil {
			slog.Warn("could not terminate failed downstream session", "server", serverIDOf(config), "error", cleanupErr)
		}
		conn.mu.Lock()
		conn.protocol = nil
		conn.sessionIDValue = ""
		conn.recoveryErr = err
		conn.mu.Unlock()
	}()
	timeout := r.connectTimeout
	if timeout <= 0 {
		timeout = defaultConnectTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// The outer connect deadline and the per-request deadline both apply to
	// discovery and initialization; the earlier deadline bounds each exchange.
	if r.discoverModernMCP(ctx, conn, config) {
		return nil
	}
	result, err := r.exchange(ctx, conn, config, "initialize", map[string]any{
		"protocolVersion": legacyProtocolVersion,
		"capabilities":    mcpapps.ClientCapabilities(),
		"clientInfo":      map[string]string{"name": "mcp-platform-gateway", "version": "0.1.0-go"},
	}, 1)
	if err != nil {
		return fmt.Errorf("initialize response is not an MCP handshake: %w", err)
	}
	protocol, err := parseHandshakeResult(result)
	if err != nil {
		return fmt.Errorf("initialize response is not an MCP handshake: %w", err)
	}
	conn.mu.Lock()
	conn.protocol = protocol
	conn.mu.Unlock()
	if _, err := r.exchange(ctx, conn, config, "notifications/initialized", nil, nil); err != nil {
		return fmt.Errorf("notify initialized downstream: %w", err)
	}
	return nil
}

// discoverModernMCP selects the current stateless wire protocol only when the
// peer explicitly advertises it. Older peers continue through initialize.
func (r *Registry) discoverModernMCP(ctx context.Context, conn *podConn, config RouteConfig) bool {
	raw, err := r.exchange(ctx, conn, config, "server/discover",
		frameParams(nil, modernProtocolVersion, false), 1)
	if err != nil {
		return false
	}
	var result struct {
		SupportedVersions []string       `json:"supportedVersions"`
		Capabilities      map[string]any `json:"capabilities"`
		Instructions      string         `json:"instructions"`
		Meta              map[string]any `json:"_meta"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return false
	}
	for _, version := range result.SupportedVersions {
		if version != modernProtocolVersion {
			continue
		}
		serverInfo, _ := result.Meta["io.modelcontextprotocol/serverInfo"].(map[string]any)
		if result.Capabilities == nil {
			result.Capabilities = map[string]any{}
		}
		conn.mu.Lock()
		conn.protocol = &contracts.McpProtocolDiagnostics{
			NegotiatedVersion: modernProtocolVersion, Era: eraModern,
			ServerInfo: serverInfo, Instructions: result.Instructions,
			Capabilities: result.Capabilities, Cache: map[string]contracts.McpCacheHint{},
			ConnectedAt: time.Now().UTC().Format(time.RFC3339),
		}
		conn.mu.Unlock()
		return true
	}
	return false
}

func (r *Registry) discoverCapabilities(ctx context.Context, serverID string, config RouteConfig) {
	r.mu.RLock()
	entry, ok := r.servers[serverID]
	if !ok {
		r.mu.RUnlock()
		return
	}
	// Pick one live connection for discovery.
	var conn *podConn
	for _, c := range entry.connections {
		if c.status.Alive() {
			conn = c
			break
		}
	}
	r.mu.RUnlock()

	if conn == nil {
		return
	}

	// Which groups the downstream actually declared decides how a listing failure is
	// read (see listMethod).
	advertised := advertisedCapabilities(conn)

	// A failed listing of an advertised group is a broken server, not an empty one:
	// the capability set is recorded only when every advertised group answered.
	// Leaving the server "connected" with zero tools is how a downstream that
	// cannot list anything gets presented as one that lists nothing — the Node
	// Gateway marks it errored instead, because discovery runs inside its connect
	// try-block.
	rawTools, err := r.listMethod(ctx, conn, config, "tools/list", "tools", advertised["tools"])
	if err != nil {
		r.failCapabilityDiscovery(serverID, err)
		return
	}
	rawResources, err := r.listMethod(ctx, conn, config, "resources/list", "resources", advertised["resources"])
	if err != nil {
		r.failCapabilityDiscovery(serverID, err)
		return
	}
	// Resource templates have no separate capability bit. Older peers may
	// implement resources/list without this optional listing method.
	rawTemplates, err := r.listPages(ctx, conn, config, "resources/templates/list", "resourceTemplates", false, true)
	if err != nil {
		r.failCapabilityDiscovery(serverID, err)
		return
	}
	rawPrompts, err := r.listMethod(ctx, conn, config, "prompts/list", "prompts", advertised["prompts"])
	if err != nil {
		r.failCapabilityDiscovery(serverID, err)
		return
	}

	tools := parseTools(rawTools)
	resources := parseResources(rawResources)
	templates := parseResourceTemplates(rawTemplates)
	prompts := parsePrompts(rawPrompts)

	r.mu.Lock()
	if entry, ok := r.servers[serverID]; ok {
		entry.snapshot.Tools = tools
		entry.snapshot.Resources = resources
		entry.snapshot.ResourceTemplates = templates
		entry.snapshot.Prompts = prompts
	}
	r.mu.Unlock()

	slog.Info("discovered capabilities",
		"server", serverID,
		"tools", len(tools),
		"resources", len(resources),
		"resourceTemplates", len(templates),
		"prompts", len(prompts),
	)
}

// listMethod lists one capability group.
//
// advertised is whether the downstream declared the group in its initialize
// result — the TypeScript client's `capabilities?.tools` check. An advertised
// group that cannot be listed returns an error, which the caller turns into a
// server error status. An unadvertised group is still queried: this build has
// always done that, and some peers answer without declaring, but a failure there
// is tolerated because "method not found" is a conformant answer for a capability
// that was never claimed.
func (r *Registry) listMethod(ctx context.Context, conn *podConn, config RouteConfig, method, key string, advertised bool) ([]any, error) {
	return r.listPages(ctx, conn, config, method, key, advertised, false)

}

// advertisedCapabilities reports the capability groups the downstream declared in
// its initialize result, the way the TypeScript client reads
// `client.getServerCapabilities()`. The values are read with JSON truthiness, so a
// declared-but-empty object counts as declared — it does in JavaScript too.
func advertisedCapabilities(conn *podConn) map[string]bool {
	protocol := conn.protocolSnapshot()
	advertised := map[string]bool{}
	if protocol == nil {
		return advertised
	}
	for _, group := range []string{"tools", "resources", "prompts"} {
		if truthyJSON(protocol.Capabilities[group]) {
			advertised[group] = true
		}
	}
	return advertised
}

// truthyJSON reports whether a decoded JSON value is truthy in JavaScript terms.
func truthyJSON(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case float64:
		return typed != 0
	default:
		// Objects and arrays are truthy even when empty, which is what
		// `capabilities.tools = {}` arrives as.
		return true
	}
}

// failCapabilityDiscovery marks a server errored because it could not list what it
// advertised. The next reload retries it, so this is a state, not a permanent
// verdict.
func (r *Registry) failCapabilityDiscovery(serverID string, err error) {
	r.mu.Lock()
	if entry, ok := r.servers[serverID]; ok {
		entry.snapshot.Status = StatusError
		entry.snapshot.Error = "capability discovery failed: " + err.Error()
	}
	r.mu.Unlock()
	slog.Error("capability discovery failed", "server", serverID, "error", err)
}

// sessionID returns the negotiated session id, if the downstream issued one.
func (c *podConn) sessionID() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.sessionIDValue
}

// rememberSession records a session id the downstream handed out.
func (c *podConn) rememberSession(sessionID string) {
	if strings.TrimSpace(sessionID) == "" {
		return
	}
	c.mu.Lock()
	c.sessionIDValue = sessionID
	c.mu.Unlock()
}

// serverIDOf is a fallback label for diagnostics when no id is in scope.
func serverIDOf(config RouteConfig) string {
	if config.DisplayName != "" {
		return config.DisplayName
	}
	return config.URL
}

func parseTools(items []any) []Tool {
	var tools []Tool
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _ := m["name"].(string)
		if name == "" {
			continue
		}
		t := Tool{Name: name, Descriptor: m}
		t.Title, _ = m["title"].(string)
		if desc, ok := m["description"].(string); ok {
			t.Description = desc
		}
		if schema, ok := m["inputSchema"].(map[string]any); ok {
			t.InputSchema = schema
		}
		if meta, ok := m["_meta"].(map[string]any); ok {
			t.Meta = meta
		}
		tools = append(tools, t)
	}
	return tools
}

func parseResources(items []any) []Resource {
	var resources []Resource
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		uri, _ := m["uri"].(string)
		if uri == "" {
			continue
		}
		r := Resource{Descriptor: m, URI: uri}
		if name, ok := m["name"].(string); ok {
			r.Name = name
		}
		if mt, ok := m["mimeType"].(string); ok {
			r.MimeType = mt
		}
		resources = append(resources, r)
	}
	return resources
}

func parseResourceTemplates(items []any) []ResourceTemplate {
	var templates []ResourceTemplate
	for _, item := range items {
		descriptor, ok := item.(map[string]any)
		if !ok {
			continue
		}
		uri, _ := descriptor["uriTemplate"].(string)
		if uri == "" {
			continue
		}
		entry := ResourceTemplate{Descriptor: descriptor, URITemplate: uri}
		entry.Name, _ = descriptor["name"].(string)
		entry.MimeType, _ = descriptor["mimeType"].(string)
		templates = append(templates, entry)
	}
	return templates
}

func parsePrompts(items []any) []Prompt {
	var prompts []Prompt
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _ := m["name"].(string)
		if name == "" {
			continue
		}
		p := Prompt{Descriptor: m, Name: name}
		if desc, ok := m["description"].(string); ok {
			p.Description = desc
		}
		prompts = append(prompts, p)
	}
	return prompts
}
