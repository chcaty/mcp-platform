package manifest

import (
	"fmt"
	"slices"

	"github.com/mcp-platform/contracts"
	"gopkg.in/yaml.v3"
)

// Issue is one manifest validation finding.
type Issue struct {
	// Path is the manifest-internal location, e.g. `$.runtime.port`.
	Path    string
	Message string
}

// Result is the outcome of parsing one manifest.
type Result struct {
	// Manifest is present only when no fatal top-level shape error occurred.
	Manifest *contracts.McpYaml
	Issues   []Issue
}

// Parse parses and validates the optional manifest of an MCP directory.
func Parse(text string) Result {
	var decoded any
	if err := yaml.Unmarshal([]byte(text), &decoded); err != nil {
		return Result{Issues: []Issue{{Path: "$", Message: err.Error()}}}
	}
	decoded = normalizeYAMLValue(decoded)
	// An empty or explicitly null document means "no manifest": defaults apply.
	if decoded == nil {
		return validate(map[string]any{})
	}
	return validate(decoded)
}

// normalizeYAMLValue rewrites decoded YAML containers into the plain Go shapes
// the validators expect.
func normalizeYAMLValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, item := range typed {
			result[key] = normalizeYAMLValue(item)
		}
		return result
	case map[any]any:
		result := make(map[string]any, len(typed))
		for key, item := range typed {
			result[fmt.Sprint(key)] = normalizeYAMLValue(item)
		}
		return result
	case []any:
		result := make([]any, len(typed))
		for index, item := range typed {
			result[index] = normalizeYAMLValue(item)
		}
		return result
	default:
		return value
	}
}

// validate validates an already-decoded manifest value.
func validate(value any) Result {
	if value == nil {
		return Result{Issues: []Issue{{Path: "$", Message: "expected an mcp.yaml object"}}}
	}
	issues := []Issue{}
	record, ok := asRecord(value, "$", &issues)
	if !ok {
		return Result{Issues: issues}
	}

	manifest := &contracts.McpYaml{}
	if id, present := optionalStringField(record, "id", "$.id", &issues, "id"); present {
		if !mcpIDPattern.MatchString(id) {
			issues = append(issues, Issue{Path: "$.id", Message: "id must match " + IDPattern})
		} else {
			manifest.ID = id
		}
	}
	if displayName, present := optionalStringField(record, "displayName", "$.displayName", &issues, "displayName"); present {
		manifest.DisplayName = displayName
	}
	if value, present := record["metadata"]; present {
		metadata, err := contracts.ParseMCPMetadata(value)
		if err != nil {
			issues = append(issues, Issue{Path: "$.metadata", Message: err.Error()})
		} else {
			manifest.Metadata = metadata
		}
	}
	if development := normalizeDevelopment(record, "development", "$.development", &issues); development != nil {
		manifest.Development = development
	}
	if imageRecord, present := recordField(record, "image", "$.image", &issues); present {
		image := contracts.McpImageSpec{}
		if name, present := optionalStringField(imageRecord, "name", "$.image.name", &issues, "image name"); present {
			image.Name = name
		}
		if tagsValue, present := imageRecord["tags"]; present {
			items, ok := tagsValue.([]any)
			if !ok {
				issues = append(issues, Issue{Path: "$.image.tags", Message: "image.tags must be a list of strings"})
			} else {
				tags := []string{}
				for index, item := range items {
					tag, ok := item.(string)
					if !ok || !imageTagPattern.MatchString(tag) {
						issues = append(issues, Issue{
							Path:    fmt.Sprintf("$.image.tags[%d]", index),
							Message: "tag must be a valid image tag",
						})
						continue
					}
					if !slices.Contains(tags, tag) {
						tags = append(tags, tag)
					}
				}
				if len(tags) > 0 {
					image.Tags = tags
				}
			}
		}
		if image.Name != "" || len(image.Tags) > 0 {
			manifest.Image = &image
		}
	}
	build := normalizeBuild(record, "build", "$.build", &issues)
	manifest.Build = &build
	runtime := normalizeRuntime(record, "runtime", "$.runtime", &issues)
	manifest.Runtime = &runtime
	return Result{Manifest: manifest, Issues: issues}
}
