package platform

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"

	"github.com/mcp-platform/contracts"
)

// StdioNotSupported is the rejection reason for a stdio server registration.
// The Gateway is a stateless HTTP data plane, so a stdio entry could never be
// routed. Mirrors STDIO_NOT_SUPPORTED in server-validation.ts.
const StdioNotSupported = "stdio MCP servers are not supported: the Gateway only speaks Streamable HTTP. Declare the service in a repository mcp.yaml (or the local mcp-services directory) so the execution plane publishes an HTTP endpoint for it."

var subjectTypes = map[string]bool{"authenticated": true, "user": true, "group": true, "role": true}
var accessActions = map[string]bool{"discover": true, "call": true, "manage": true}

// headerNamePattern is the HTTP field-name shape a downstream `api-key`
// authentication header must have. It is the tchar production of RFC 9110, and it
// mirrors HEADER_NAME in the removed apps/manager/src/downstream-auth.ts: without it a name
// like "X API Key" is stored happily and only fails when net/http refuses to write
// the request, far from the configuration mistake.
var headerNamePattern = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

// ValidateServerConfig validates a raw JSON server body exactly the way the
// Node.js Manager did (presence of every required key is checked on the raw
// object, so an omitted `enabled` is a rejection rather than a silent false).
// It returns the decoded config and a rejection reason ("" when valid).
func ValidateServerConfig(value any) (*contracts.McpServerConfig, string) {
	raw, ok := value.(map[string]any)
	if !ok {
		return nil, "Invalid MCP server configuration"
	}
	displayName, ok := raw["displayName"].(string)
	if !ok || strings.TrimSpace(displayName) == "" {
		return nil, "Invalid MCP server configuration"
	}
	if _, ok := raw["enabled"].(bool); !ok {
		return nil, "Invalid MCP server configuration"
	}
	if _, ok := raw["expose"].(bool); !ok {
		return nil, "Invalid MCP server configuration"
	}
	transport, _ := raw["transport"].(string)

	switch transport {
	case "stdio":
		command, ok := raw["command"].(string)
		if !ok || command == "" {
			return nil, "Invalid MCP server configuration"
		}
		if args, present := raw["args"]; present && !isStringArray(args) {
			return nil, "Invalid MCP server configuration"
		}
		if cwd, present := raw["cwd"]; present {
			if _, ok := cwd.(string); !ok {
				return nil, "Invalid MCP server configuration"
			}
		}
		if env, present := raw["env"]; present {
			if _, ok := StringRecord(env); !ok {
				return nil, "Invalid MCP server configuration"
			}
		}
	case "http":
		rawURL, ok := raw["url"].(string)
		if !ok || !isHTTPURL(rawURL) {
			return nil, "Invalid MCP server configuration"
		}
		if headers, present := raw["headers"]; present {
			if _, ok := StringRecord(headers); !ok {
				return nil, "Invalid MCP server configuration"
			}
		}
		if auth, present := raw["authentication"]; present {
			if _, ok := ValidDownstreamAuthentication(auth); !ok {
				return nil, "Invalid MCP server configuration"
			}
		}
	default:
		return nil, "Invalid MCP server configuration"
	}

	// A Console body arrives as generic JSON and is validated as such, then the
	// typed shape is what the rest of the code wants; the round trip is the only
	// honest conversion, and it lives in one place so the three callers cannot
	// drift on error handling.
	var config contracts.McpServerConfig
	if err := DecodeInto(value, &config); err != nil {
		return nil, "Invalid MCP server configuration"
	}
	return &config, ""
}

// DecodeInto re-decodes an already parsed JSON value into a typed target.
//
// It exists because the management API validates request bodies as
// `map[string]any` (that is what the TypeScript handlers did) and then needs the
// typed shape: a marshal/unmarshal round trip is the only correct conversion.
func DecodeInto(value, target any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(encoded, target)
}

// ServerConfigRejection returns the rejection reason for a management-API
// server body, or "" when the configuration is usable.
func ServerConfigRejection(value any) string {
	_, reason := ValidateServerConfig(value)
	if reason != "" {
		return reason
	}
	if config, _ := ValidateServerConfig(value); config != nil && config.Transport == "stdio" {
		return StdioNotSupported
	}
	return ""
}

// ValidDownstreamAuthentication validates a downstream authentication object.
func ValidDownstreamAuthentication(value any) (*contracts.DownstreamAuthentication, bool) {
	raw, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	authType, _ := raw["type"].(string)
	secretRef, _ := raw["secretRef"].(string)
	// The TypeScript check is `!auth.secretRef.trim()`: a whitespace-only
	// reference is not a reference. Storing one accepted a configuration whose
	// failure only surfaced when the Gateway tried to resolve it.
	if strings.TrimSpace(secretRef) == "" {
		return nil, false
	}
	switch authType {
	case "bearer":
		return &contracts.DownstreamAuthentication{Type: authType, SecretRef: secretRef}, true
	case "api-key":
		header, _ := raw["header"].(string)
		if !headerNamePattern.MatchString(header) {
			return nil, false
		}
		return &contracts.DownstreamAuthentication{Type: authType, SecretRef: secretRef, Header: header}, true
	}
	return nil, false
}

// ValidAccessGrants validates an access-grant list.
func ValidAccessGrants(value any) ([]contracts.AccessGrant, bool) {
	items, ok := value.([]any)
	if !ok {
		return nil, false
	}
	grants := make([]contracts.AccessGrant, 0, len(items))
	for _, item := range items {
		raw, ok := item.(map[string]any)
		if !ok {
			return nil, false
		}
		subjectType, _ := raw["subjectType"].(string)
		subjectID, _ := raw["subjectId"].(string)
		serverID, _ := raw["serverId"].(string)
		if !subjectTypes[subjectType] || subjectID == "" || serverID == "" {
			return nil, false
		}
		actionsRaw, ok := raw["actions"].([]any)
		if !ok || len(actionsRaw) == 0 {
			return nil, false
		}
		actions := make([]string, 0, len(actionsRaw))
		for _, action := range actionsRaw {
			name, ok := action.(string)
			if !ok || !accessActions[name] {
				return nil, false
			}
			actions = append(actions, name)
		}
		grants = append(grants, contracts.AccessGrant{
			SubjectType: subjectType,
			SubjectID:   subjectID,
			ServerID:    serverID,
			Actions:     actions,
		})
	}
	return grants, true
}

func isStringArray(value any) bool {
	items, ok := value.([]any)
	if !ok {
		return false
	}
	for _, item := range items {
		if _, ok := item.(string); !ok {
			return false
		}
	}
	return true
}

func isHTTPURL(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil {
		return false
	}
	return parsed.Scheme == "http" || parsed.Scheme == "https"
}
