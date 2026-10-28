package manifest

import (
	"fmt"
	"slices"
	"strings"

	"github.com/mcp-platform/contracts"
)

// normalizeDevelopment validates local development process settings.
func normalizeDevelopment(record map[string]any, key, issuePath string, issues *[]Issue) *contracts.McpDevelopmentSpec {
	value, present := record[key]
	if !present {
		return nil
	}
	object, ok := asRecord(value, issuePath, issues)
	if !ok {
		return nil
	}
	command := stringListField(object, "startCommand", issuePath+".startCommand", issues, "startCommand")
	if len(command) == 0 {
		*issues = append(*issues, Issue{
			Path:    issuePath + ".startCommand",
			Message: "development.startCommand must contain at least one item",
		})
	}
	development := &contracts.McpDevelopmentSpec{StartCommand: command}
	if development.StartCommand == nil {
		development.StartCommand = []string{}
	}
	if value, present := object["autoRestart"]; present {
		if enabled, ok := value.(bool); ok {
			development.AutoRestart = &enabled
		} else {
			*issues = append(*issues, Issue{
				Path:    issuePath + ".autoRestart",
				Message: "development.autoRestart must be a boolean",
			})
		}
	}
	if runtimeValue, present := object["runtime"]; present {
		switch runtimeName := fmt.Sprint(runtimeValue); runtimeName {
		case "auto", "python", "node", "command":
			development.Runtime = runtimeName
		default:
			*issues = append(*issues, Issue{
				Path:    issuePath + ".runtime",
				Message: "runtime must be auto, python, node, or command",
			})
		}
	}
	if portValue, present := object["port"]; present {
		if port, ok := asInteger(portValue); ok && port >= 1 && port <= 65535 {
			development.Port = port
		} else {
			*issues = append(*issues, Issue{
				Path:    issuePath + ".port",
				Message: "development.port must be an integer between 1 and 65535",
			})
		}
	}
	if envFile, present := optionalStringField(object, "envFile", issuePath+".envFile", issues, "envFile"); present {
		if strings.Contains(envFile, "..") {
			*issues = append(*issues, Issue{
				Path:    issuePath + ".envFile",
				Message: "envFile must stay inside the MCP directory",
			})
		} else {
			development.EnvFile = envFile
		}
	}
	if env := stringMapField(object, "env", issuePath+".env", issues, "environment"); len(env) > 0 {
		development.Env = env
	}
	if inheritEnv := stringListField(object, "inheritEnv", issuePath+".inheritEnv", issues, "inheritEnv"); inheritEnv != nil {
		valid := []string{}
		for _, item := range inheritEnv {
			if !envKeyPattern.MatchString(item) {
				*issues = append(*issues, Issue{
					Path:    issuePath + ".inheritEnv",
					Message: fmt.Sprintf("invalid environment name %q", item),
				})
				continue
			}
			if !slices.Contains(valid, item) {
				valid = append(valid, item)
			}
		}
		if len(valid) > 0 {
			development.InheritEnv = valid
		}
	}
	if len(command) == 0 {
		return nil
	}
	return development
}

// normalizeBuild validates `build`, applying the documented defaults.
