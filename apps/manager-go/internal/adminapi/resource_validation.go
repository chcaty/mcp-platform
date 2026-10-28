package adminapi

import (
	"regexp"
	"strings"

	"github.com/mcp-platform/contracts"
)

// apiDockerMemoryPattern mirrors DOCKER_MEMORY_PATTERN in packages/mcp-yaml.
var apiDockerMemoryPattern = regexp.MustCompile(`(?i)^[0-9]+(?:\.[0-9]+)?[kmgtp]?b?$`)

// apiDockerMemoryError mirrors the TypeScript rejection message.
const apiDockerMemoryError = `resources.memory must look like "512m", "2g" or "512mb"`

// apiNormalizeDockerResources validates a deploy-time resource override. The
// drivers only understand Docker resource syntax, so an override that did not
// come from mcp.yaml is checked here; the returned error is the 400 body.
func apiNormalizeDockerResources(value any) (*contracts.McpDockerResources, string) {
	if value == nil {
		return nil, ""
	}
	input, ok := value.(map[string]any)
	if !ok {
		return nil, "resources must be an object"
	}
	resources := &contracts.McpDockerResources{}
	used := false
	if raw, present := input["cpus"]; present {
		cpus, ok := apiPositiveNumber(raw)
		if !ok {
			return nil, "resources.cpus must be a positive number"
		}
		resources.CPUs = cpus
		used = true
	}
	if raw, present := input["memory"]; present {
		memory, ok := raw.(string)
		if !ok {
			return nil, apiDockerMemoryError
		}
		trimmed := strings.TrimSpace(memory)
		if !apiDockerMemoryPattern.MatchString(trimmed) {
			return nil, apiDockerMemoryError
		}
		resources.Memory = strings.ToLower(trimmed)
		used = true
	}
	if !used {
		return nil, ""
	}
	return resources, ""
}

// apiDeploymentIDPattern mirrors the pipeline deployment-id guard.
var apiDeploymentIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)
