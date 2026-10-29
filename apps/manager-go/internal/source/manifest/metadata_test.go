package manifest_test

import (
	"testing"

	mcpmanifest "github.com/mcp-platform/manager/internal/source/manifest"
)

func TestParseMetadataIsOptionalAndValidated(t *testing.T) {
	legacy := mcpmanifest.Parse("id: weather\n")
	if len(legacy.Issues) != 0 || legacy.Manifest.Metadata != nil {
		t.Fatalf("legacy manifest changed: %#v", legacy)
	}
	valid := mcpmanifest.Parse("metadata:\n  description: ' Weather '\n  categories: [Utilities, Utilities]\n  documentationUrl: https://docs.example.test/weather\n")
	if len(valid.Issues) != 0 || valid.Manifest.Metadata.Description != "Weather" || len(valid.Manifest.Metadata.Categories) != 1 {
		t.Fatalf("valid metadata was not normalized: %#v", valid)
	}
	for _, input := range []string{
		"metadata: []", "metadata: null", "metadata:\n  description: 123", "metadata:\n  tags: [null]",
		"metadata:\n  documentationUrl: javascript:alert(1)", "metadata:\n  env: {TOKEN: secret}",
	} {
		result := mcpmanifest.Parse(input)
		if len(result.Issues) != 1 || result.Issues[0].Path != "$.metadata" {
			t.Fatalf("invalid metadata must identify its field: input=%q, result=%#v", input, result)
		}
	}
}
