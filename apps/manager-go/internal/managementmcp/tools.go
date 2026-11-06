package managementmcp

import "github.com/mcp-platform/manager/internal/authorization"

// Tool describes one model operation. The MCP endpoint and its executor use
// the same definition to check the required permission and permitted inputs.
type Tool struct {
	Permission  string
	description string
	input       toolInput
}

type toolInput struct {
	Type                 string         `json:"type"`
	Properties           map[string]any `json:"properties"`
	Required             []string       `json:"required,omitempty"`
	AdditionalProperties bool           `json:"additionalProperties"`
}

// LookupTool returns the definition used to advertise and execute a tool.
func LookupTool(name string) (Tool, bool) {
	tool, ok := tools[name]
	return tool, ok
}

// AllowsArgument reports whether this tool accepts the named input.
func (t Tool) AllowsArgument(name string) bool {
	_, ok := t.input.Properties[name]
	return ok
}

// These patterns also protect IDs used as HTTP path segments by the executor.
const (
	IdentifierPattern = `^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$`
	ImageTagPattern   = `^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`
)

var tools = toolDefinitions()

func toolDefinitions() map[string]Tool {
	identifier := func(description string) map[string]any {
		return map[string]any{"type": "string", "pattern": IdentifierPattern, "description": description}
	}
	buildProperties := func() map[string]any {
		return map[string]any{
			"repoId": identifier("Existing repository ID."),
			"mcpId":  identifier("Exact MCP ID within the authorization code's scope."),
			"ref":    map[string]any{"type": "string", "pattern": "^[0-9a-fA-F]{40}$", "description": "Immutable full 40-character Git commit SHA; resolve a branch or tag before calling."},
		}
	}
	logProperties := func(id, description string) map[string]any {
		return map[string]any{
			id:           identifier(description),
			"byteOffset": map[string]any{"type": "integer", "minimum": 0, "description": "Byte cursor returned by an earlier log read."},
			"generation": map[string]any{"type": "string", "maxLength": 128, "description": "Opaque log generation returned with the byte cursor."},
			"lineOffset": map[string]any{"type": "integer", "minimum": 0, "description": "Legacy line offset when no byte cursor is available."},
			"lines":      map[string]any{"type": "integer", "minimum": 1, "maximum": 2000, "description": "Maximum log lines to return."},
		}
	}
	return map[string]Tool{
		"list_mcps":           {description: "List only MCPs covered by this authorization code.", input: objectSchema(nil)},
		"list_repositories":   {description: "List repositories that contain an authorized MCP.", input: objectSchema(nil)},
		"list_builds":         {description: "List builds belonging to authorized MCPs.", input: objectSchema(nil)},
		"list_deployments":    {description: "List deployments belonging to authorized MCPs.", input: objectSchema(nil)},
		"read_build_log":      {description: "Read a bounded log page for a build of an authorized MCP.", input: objectSchema(logProperties("buildId", "Existing build ID."), "buildId")},
		"read_deployment_log": {description: "Read a bounded log page for a deployment of an authorized MCP.", input: objectSchema(logProperties("deploymentId", "Existing deployment ID."), "deploymentId")},
		"build_mcp":           {description: "Build an authorized MCP from an immutable Git commit. Requires deploy permission.", Permission: authorization.PermissionDeploy, input: objectSchema(buildProperties(), "repoId", "mcpId", "ref")},
		"deploy_mcp": {description: "Deploy an existing image tag of an authorized MCP. Requires deploy permission.", Permission: authorization.PermissionDeploy, input: objectSchema(map[string]any{
			"repoId":       identifier("Existing repository ID."),
			"mcpId":        identifier("Exact authorized MCP ID."),
			"tag":          map[string]any{"type": "string", "pattern": ImageTagPattern, "description": "Existing built image tag."},
			"deploymentId": identifier("Existing deployment ID to replace, if any."),
		}, "repoId", "mcpId", "tag")},
		"create_pipeline":     {description: "Build and deploy an authorized MCP from an immutable Git commit. Requires deploy permission.", Permission: authorization.PermissionDeploy, input: objectSchema(buildProperties(), "repoId", "mcpId", "ref")},
		"retry_deployment":    {description: "Retry an existing deployment belonging to an authorized MCP. Requires deploy permission.", Permission: authorization.PermissionDeploy, input: objectSchema(map[string]any{"deploymentId": identifier("Existing deployment ID.")}, "deploymentId")},
		"rollback_deployment": {description: "Roll back an existing deployment belonging to an authorized MCP. Requires deploy permission.", Permission: authorization.PermissionDeploy, input: objectSchema(map[string]any{"deploymentId": identifier("Existing deployment ID.")}, "deploymentId")},
		"publish_tools":       {description: "Publish tools for an existing Console publication whose source MCPs are authorized. Requires publish permission.", Permission: authorization.PermissionPublish, input: objectSchema(map[string]any{"publicationId": identifier("Existing Console publication ID.")}, "publicationId")},
	}
}

func objectSchema(properties map[string]any, required ...string) toolInput {
	if properties == nil {
		properties = map[string]any{}
	}
	return toolInput{Type: "object", Properties: properties, Required: required}
}
