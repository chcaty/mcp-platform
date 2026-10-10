package manifest

import (
	"fmt"
	"strings"

	"github.com/mcp-platform/contracts"
)

func normalizeRuntime(record map[string]any, key, issuePath string, issues *[]Issue) contracts.McpRuntimeSpec {
	runtime := DefaultRuntime()
	value, present := record[key]
	if !present {
		return runtime
	}
	object, ok := asRecord(value, issuePath, issues)
	if !ok {
		return runtime
	}
	if portValue, present := object["port"]; !present {
		*issues = append(*issues, Issue{Path: issuePath + ".port", Message: "runtime.port is required"})
	} else if port, ok := asInteger(portValue); !ok || port < 1 || port > 65535 {
		*issues = append(*issues, Issue{
			Path:    issuePath + ".port",
			Message: "runtime.port must be an integer between 1 and 65535",
		})
	} else {
		runtime.Port = port
	}
	normalizePathField(object, "healthPath", issuePath, issues, &runtime)
	normalizePathField(object, "mcpPath", issuePath, issues, &runtime)

	// Multi-endpoint mode: `runtime.endpoints` (>=2) supersedes `runtime.mcpPath`.
	var endpoints []contracts.McpEndpointSpec
	if endpointsValue, present := object["endpoints"]; present {
		endpoints = normalizeEndpoints(endpointsValue, issuePath+".endpoints", issues)
		if endpoints != nil {
			if _, hasMcpPath := object["mcpPath"]; hasMcpPath {
				*issues = append(*issues, Issue{
					Path:    issuePath + ".endpoints",
					Message: `declare either "runtime.mcpPath" or "runtime.endpoints", not both`,
				})
				endpoints = nil
			} else if len(endpoints) < 2 {
				*issues = append(*issues, Issue{
					Path:    issuePath + ".endpoints",
					Message: `runtime.endpoints must declare at least two endpoints; use "runtime.mcpPath" for a single endpoint`,
				})
				endpoints = nil
			}
		}
	}
	if endpoints != nil {
		runtime.McpPath = ""
		runtime.Endpoints = endpoints
	}

	if env := stringMapField(object, "env", issuePath+".env", issues, "environment"); len(env) > 0 {
		runtime.Env = env
	}
	if docker := normalizeDocker(object, "docker", issuePath+".docker", issues); docker != nil {
		runtime.Docker = docker
	}
	if replicasValue, present := object["replicas"]; present {
		if replicas, ok := asInteger(replicasValue); ok && replicas >= 1 && replicas <= 100 {
			runtime.Replicas = replicas
		} else {
			*issues = append(*issues, Issue{
				Path:    issuePath + ".replicas",
				Message: "replicas must be an integer between 1 and 100",
			})
		}
	}
	if autoscalingValue, present := object["autoscaling"]; present {
		if autoscaling := normalizeAutoscaling(autoscalingValue, issuePath+".autoscaling", issues); autoscaling != nil {
			runtime.Autoscaling = autoscaling
		}
	}
	return runtime
}

// normalizePathField validates one runtime path field.
func normalizePathField(object map[string]any, key, issuePath string, issues *[]Issue, runtime *contracts.McpRuntimeSpec) {
	value, present := object[key]
	if !present {
		return
	}
	text, ok := value.(string)
	if !ok || strings.TrimSpace(text) == "" {
		*issues = append(*issues, Issue{Path: issuePath + "." + key, Message: key + " must be a non-empty string"})
		return
	}
	if !strings.HasPrefix(text, "/") {
		*issues = append(*issues, Issue{Path: issuePath + "." + key, Message: key + ` must start with "/"`})
		return
	}
	if key == "healthPath" {
		runtime.HealthPath = text
	} else {
		runtime.McpPath = text
	}
}

// normalizeEndpoints validates `runtime.endpoints`: a list of
// {path, id?, displayName?}.
func normalizeEndpoints(value any, issuePath string, issues *[]Issue) []contracts.McpEndpointSpec {
	items, ok := value.([]any)
	if !ok {
		*issues = append(*issues, Issue{Path: issuePath, Message: "endpoints must be a list of endpoints"})
		return nil
	}
	endpoints := []contracts.McpEndpointSpec{}
	seenPaths := map[string]bool{}
	valid := true
	for index, item := range items {
		itemPath := fmt.Sprintf("%s[%d]", issuePath, index)
		object, ok := asRecord(item, itemPath, issues)
		if !ok {
			valid = false
			continue
		}
		rawPath, present := optionalStringField(object, "path", itemPath+".path", issues, "endpoint path")
		switch {
		case !present:
			valid = false
		case !strings.HasPrefix(rawPath, "/"):
			*issues = append(*issues, Issue{Path: itemPath + ".path", Message: `endpoint path must start with "/"`})
			valid = false
		case seenPaths[rawPath]:
			*issues = append(*issues, Issue{
				Path:    itemPath + ".path",
				Message: fmt.Sprintf("duplicate endpoint path %q", rawPath),
			})
			valid = false
		default:
			seenPaths[rawPath] = true
		}
		endpoint := contracts.McpEndpointSpec{Path: rawPath}
		if endpointID, present := optionalStringField(object, "id", itemPath+".id", issues, "endpoint id"); present {
			if !mcpIDPattern.MatchString(endpointID) {
				*issues = append(*issues, Issue{
					Path:    itemPath + ".id",
					Message: "endpoint id must match " + IDPattern,
				})
			} else {
				endpoint.ID = endpointID
			}
		}
		if displayName, present := optionalStringField(object, "displayName", itemPath+".displayName", issues, "displayName"); present {
			endpoint.DisplayName = displayName
		}
		if endpoint.Path != "" {
			endpoints = append(endpoints, endpoint)
		}
	}
	if !valid || len(endpoints) == 0 {
		return nil
	}
	return endpoints
}

// normalizeAutoscaling validates `runtime.autoscaling`.
func normalizeAutoscaling(value any, issuePath string, issues *[]Issue) *contracts.McpAutoscalingSpec {
	object, ok := asRecord(value, issuePath, issues)
	if !ok {
		return nil
	}
	enabled, ok := object["enabled"].(bool)
	if !ok {
		*issues = append(*issues, Issue{
			Path:    issuePath + ".enabled",
			Message: "autoscaling.enabled is required and must be a boolean",
		})
		return nil
	}
	autoscaling := &contracts.McpAutoscalingSpec{Enabled: enabled}
	replicaCount := func(key string, target *int) {
		value, present := object[key]
		if !present {
			return
		}
		if count, ok := asInteger(value); ok && count >= 1 && count <= 100 {
			*target = count
			return
		}
		*issues = append(*issues, Issue{
			Path:    issuePath + "." + key,
			Message: key + " must be an integer between 1 and 100",
		})
	}
	replicaCount("minReplicas", &autoscaling.MinReplicas)
	replicaCount("maxReplicas", &autoscaling.MaxReplicas)
	if value, present := object["targetActiveTasksPerReplica"]; present {
		if target, ok := asNumber(value); ok && isFinite(target) && target > 0 && target <= 1000 {
			autoscaling.TargetActiveTasksPerReplica = target
		} else {
			*issues = append(*issues, Issue{
				Path:    issuePath + ".targetActiveTasksPerReplica",
				Message: "targetActiveTasksPerReplica must be a positive number no greater than 1000",
			})
		}
	}
	if value, present := object["cpuUtilization"]; present {
		if utilization, ok := asNumber(value); ok && isFinite(utilization) && utilization > 0 && utilization <= 100 {
			autoscaling.CPUUtilization = utilization
		} else {
			*issues = append(*issues, Issue{
				Path:    issuePath + ".cpuUtilization",
				Message: "cpuUtilization must be a percentage greater than 0 and at most 100",
			})
		}
	}
	// A window whose floor exceeds its ceiling can never converge; reject it at
	// parse time instead of letting the HPA oscillate between the two bounds.
	minimum := autoscaling.MinReplicas
	if minimum == 0 {
		minimum = contracts.MCPAutoscalingDefaults().MinReplicas
	}
	maximum := autoscaling.MaxReplicas
	if maximum == 0 {
		maximum = contracts.MCPAutoscalingDefaults().MaxReplicas
	}
	if maximum < minimum {
		*issues = append(*issues, Issue{
			Path:    issuePath + ".maxReplicas",
			Message: "autoscaling.maxReplicas must be greater than or equal to autoscaling.minReplicas",
		})
	}
	return autoscaling
}

// --- manifest value helpers ---

// asRecord reports whether a decoded value is a manifest object.
