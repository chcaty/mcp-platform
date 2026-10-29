package managementmcp

import "github.com/mcp-platform/manager/internal/authorization"

type toolSpec struct {
	name        string
	description string
	permission  string
	schema      map[string]any
}

func toolPermission(name string) string {
	switch name {
	case "build_mcp", "deploy_mcp", "create_pipeline", "retry_deployment", "rollback_deployment":
		return authorization.PermissionDeploy
	case "publish_tools":
		return authorization.PermissionPublish
	default:
		return ""
	}
}

func toolSpecs() []toolSpec {
	identifier := func(description string) map[string]any {
		return map[string]any{"type": "string", "minLength": 1, "maxLength": 256, "description": description}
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
	return []toolSpec{
		{name: "list_mcps", description: "List only MCPs covered by this authorization code.", schema: objectSchema(nil)},
		{name: "list_repositories", description: "List repositories that contain an authorized MCP.", schema: objectSchema(nil)},
		{name: "list_builds", description: "List builds belonging to authorized MCPs.", schema: objectSchema(nil)},
		{name: "list_deployments", description: "List deployments belonging to authorized MCPs.", schema: objectSchema(nil)},
		{name: "read_build_log", description: "Read a bounded log page for a build of an authorized MCP.", schema: objectSchema(logProperties("buildId", "Existing build ID."), "buildId")},
		{name: "read_deployment_log", description: "Read a bounded log page for a deployment of an authorized MCP.", schema: objectSchema(logProperties("deploymentId", "Existing deployment ID."), "deploymentId")},
		{name: "build_mcp", description: "Build an authorized MCP from an immutable Git commit. Requires deploy permission.", permission: authorization.PermissionDeploy, schema: objectSchema(buildProperties(), "repoId", "mcpId", "ref")},
		{name: "deploy_mcp", description: "Deploy an existing image tag of an authorized MCP. Requires deploy permission.", permission: authorization.PermissionDeploy, schema: objectSchema(map[string]any{
			"repoId": identifier("Existing repository ID."), "mcpId": identifier("Exact authorized MCP ID."),
			"tag": identifier("Existing built image tag."), "deploymentId": identifier("Existing deployment ID to replace, if any."),
		}, "repoId", "mcpId", "tag")},
		{name: "create_pipeline", description: "Build and deploy an authorized MCP from an immutable Git commit. Requires deploy permission.", permission: authorization.PermissionDeploy, schema: objectSchema(buildProperties(), "repoId", "mcpId", "ref")},
		{name: "retry_deployment", description: "Retry an existing deployment belonging to an authorized MCP. Requires deploy permission.", permission: authorization.PermissionDeploy, schema: objectSchema(map[string]any{"deploymentId": identifier("Existing deployment ID.")}, "deploymentId")},
		{name: "rollback_deployment", description: "Roll back an existing deployment belonging to an authorized MCP. Requires deploy permission.", permission: authorization.PermissionDeploy, schema: objectSchema(map[string]any{"deploymentId": identifier("Existing deployment ID.")}, "deploymentId")},
		{name: "publish_tools", description: "Publish tools for an existing Console publication whose source MCPs are authorized. Requires publish permission.", permission: authorization.PermissionPublish, schema: objectSchema(map[string]any{"publicationId": identifier("Existing Console publication ID.")}, "publicationId")},
	}
}

func objectSchema(properties map[string]any, required ...string) map[string]any {
	if properties == nil {
		properties = map[string]any{}
	}
	schema := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}
