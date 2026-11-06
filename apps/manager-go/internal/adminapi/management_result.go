package adminapi

import (
	"encoding/json"
	"errors"
)

// The model sees scoped business state. Its available operations are described
// by tools/list, while Console actions also include operator-only commands.
func projectManagementResult(tool string, value any) (any, error) {
	invalid := errors.New("management operation returned an unsupported result")
	switch tool {
	case "list_mcps", "list_repositories", "list_builds", "list_deployments":
		items, ok := value.([]any)
		if !ok {
			return nil, invalid
		}
		result := make([]any, 0, len(items))
		for _, item := range items {
			record, ok := item.(map[string]any)
			if !ok {
				return nil, invalid
			}
			result = append(result, managementRecord(tool, record))
		}
		return result, nil
	default:
		record, ok := value.(map[string]any)
		if ok {
			if result := managementRecord(tool, record); result != nil {
				return result, nil
			}
		}
		return nil, invalid
	}
}

func managementRecord(tool string, record map[string]any) map[string]any {
	switch tool {
	case "list_mcps":
		result := managementPick(record, "id", "displayName", "desiredState", "observedState", "error")
		if origins, ok := record["origins"].([]any); ok {
			result["origins"] = managementPickList(origins, "type", "repoId", "mcpId", "subdir", "commit", "deploymentId")
		}
		return result
	case "list_repositories":
		result := map[string]any{}
		if spec, ok := record["spec"].(map[string]any); ok {
			result["spec"] = managementPick(spec, "id", "displayName", "ref", "enabled")
		}
		if checkout, ok := record["checkout"].(map[string]any); ok {
			filtered := managementPick(checkout, "commit", "updatedAt", "syncedAt", "error")
			entries, _ := checkout["mcps"].([]any)
			filtered["mcps"] = managementPickList(entries, "repoId", "id", "displayName", "subdir", "commit", "imageRepository")
			result["checkout"] = filtered
		}
		return result
	case "list_builds", "build_mcp":
		return managementPick(record, "id", "repoId", "mcpId", "ref", "commit", "tag", "digest", "phase", "error", "createdAt", "startedAt", "finishedAt")
	case "list_deployments", "deploy_mcp", "retry_deployment", "rollback_deployment":
		return managementPick(record, "id", "repoId", "mcpId", "image", "digest", "manifestCommit", "driver", "state", "deployedAt", "updatedAt", "error")
	case "create_pipeline":
		return managementPick(record, "id", "repoId", "mcpId", "ref", "tag", "buildId", "deploymentId", "phase", "stage", "error", "createdAt", "startedAt", "finishedAt")
	case "publish_tools":
		result := managementPick(record, "id", "displayName", "enabled", "updatedAt")
		if active, ok := record["activeRevision"].(map[string]any); ok {
			result["activeRevision"] = managementPick(active, "revision", "publishedAt")
		}
		return result
	case "read_build_log", "read_deployment_log":
		lines, ok := record["lines"].([]any)
		if !ok {
			return nil
		}
		for _, line := range lines {
			if _, ok := line.(string); !ok {
				return nil
			}
		}
		result := managementPick(record, "total", "hasMore", "reset", "continued", "partial", "trimPreviousCR")
		result["lines"] = lines
		if cursor, ok := record["cursor"].(map[string]any); ok {
			result["cursor"] = managementPick(cursor, "generation", "byteOffset", "lineOffset")
		}
		return result
	default:
		return nil
	}
}

// Nested objects and arrays each require their own explicit field selection.
func managementPick(object map[string]any, keys ...string) map[string]any {
	result := make(map[string]any, len(keys))
	for _, key := range keys {
		if value, exists := object[key]; exists {
			switch value.(type) {
			case string, bool, json.Number, float64, nil:
				result[key] = value
			}
		}
	}
	return result
}

func managementPickList(items []any, keys ...string) []any {
	result := make([]any, 0, len(items))
	for _, item := range items {
		if record, ok := item.(map[string]any); ok {
			result = append(result, managementPick(record, keys...))
		}
	}
	return result
}
