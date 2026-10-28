package manifest

import (
	"maps"
	"slices"
	"strings"

	"github.com/mcp-platform/contracts"
)

func normalizeBuild(record map[string]any, key, issuePath string, issues *[]Issue) contracts.McpBuildSpec {
	build := DefaultBuild()
	value, present := record[key]
	if !present {
		return build
	}
	object, ok := asRecord(value, issuePath, issues)
	if !ok {
		return build
	}
	if context, present := optionalStringField(object, "context", issuePath+".context", issues, "context"); present {
		if strings.Contains(context, "..") {
			*issues = append(*issues, Issue{
				Path:    issuePath + ".context",
				Message: "context must stay inside the MCP directory",
			})
		} else {
			build.Context = context
		}
	}
	if dockerfile, present := optionalStringField(object, "dockerfile", issuePath+".dockerfile", issues, "dockerfile"); present {
		if strings.Contains(dockerfile, "..") {
			*issues = append(*issues, Issue{
				Path:    issuePath + ".dockerfile",
				Message: "dockerfile must stay inside the MCP directory",
			})
		} else {
			build.Dockerfile = dockerfile
		}
	}
	if args := stringMapField(object, "buildArgs", issuePath+".buildArgs", issues, "buildArg"); len(args) > 0 {
		build.BuildArgs = args
	}
	return build
}

// normalizeDocker validates `runtime.docker`; nil means "nothing declared".
func normalizeDocker(record map[string]any, key, issuePath string, issues *[]Issue) *contracts.McpDockerRuntime {
	value, present := record[key]
	if !present {
		return nil
	}
	object, ok := asRecord(value, issuePath, issues)
	if !ok {
		return nil
	}
	docker := &contracts.McpDockerRuntime{}
	if volumesValue, present := object["volumes"]; present {
		if volumesRecord, ok := asRecord(volumesValue, issuePath+".volumes", issues); ok {
			volumes := map[string]contracts.McpVolumeSpec{}
			for _, name := range slices.Sorted(maps.Keys(volumesRecord)) {
				volumePath := issuePath + ".volumes." + name
				if !volumeNamePattern.MatchString(name) {
					*issues = append(*issues, Issue{Path: volumePath, Message: "invalid volume name"})
					continue
				}
				spec, ok := normalizeVolumeSpec(volumesRecord[name], volumePath, issues)
				if !ok {
					continue
				}
				volumes[name] = spec
			}
			if len(volumes) > 0 {
				docker.Volumes = volumes
			}
		}
	}
	if labelsValue, present := object["labels"]; present {
		if labelsRecord, ok := asRecord(labelsValue, issuePath+".labels", issues); ok {
			labels := map[string]string{}
			for _, name := range slices.Sorted(maps.Keys(labelsRecord)) {
				if !labelKeyPattern.MatchString(name) {
					*issues = append(*issues, Issue{Path: issuePath + ".labels." + name, Message: "invalid docker label key"})
					continue
				}
				text, ok := labelsRecord[name].(string)
				if !ok {
					*issues = append(*issues, Issue{Path: issuePath + ".labels." + name, Message: "label value must be a string"})
					continue
				}
				labels[name] = text
			}
			if len(labels) > 0 {
				docker.Labels = labels
			}
		}
	}
	if resourcesValue, present := object["resources"]; present {
		if resourcesRecord, ok := asRecord(resourcesValue, issuePath+".resources", issues); ok {
			resources := &contracts.McpDockerResources{}
			if cpusValue, present := resourcesRecord["cpus"]; present {
				if cpus, ok := asNumber(cpusValue); ok && isFinite(cpus) && cpus > 0 {
					resources.CPUs = cpus
				} else {
					*issues = append(*issues, Issue{
						Path:    issuePath + ".resources.cpus",
						Message: "cpus must be a positive number",
					})
				}
			}
			if memoryValue, present := resourcesRecord["memory"]; present {
				if memory, ok := normalizeDockerMemory(memoryValue); ok {
					resources.Memory = memory
				} else {
					*issues = append(*issues, Issue{
						Path:    issuePath + ".resources.memory",
						Message: `memory must look like "512m", "2g" or "512mb"`,
					})
				}
			}
			if resources.CPUs > 0 || resources.Memory != "" {
				docker.Resources = resources
			}
		}
	}
	if docker.Volumes == nil && docker.Labels == nil && docker.Resources == nil {
		return nil
	}
	return docker
}

// normalizeRuntime validates `runtime`, applying the documented defaults.

// normalizeDockerMemory normalizes a Docker `--memory` value.
func normalizeDockerMemory(value any) (string, bool) {
	text, ok := value.(string)
	if !ok {
		return "", false
	}
	memory := strings.TrimSpace(text)
	if !dockerMemoryPattern.MatchString(memory) {
		return "", false
	}
	return strings.ToLower(memory), true
}
