package manifest_test

import (
	"reflect"
	"testing"

	mcpmanifest "github.com/mcp-platform/manager/internal/source/manifest"
)

func TestParseYAMLAndJSONHaveEquivalentBehavior(t *testing.T) {
	yaml := "id: weather\nbuild:\n  context: src\n  buildArgs:\n    MODE: production\nruntime:\n  port: 9000\n  endpoints:\n    - path: /weather\n    - path: /forecast\n  docker:\n    resources:\n      cpus: 0.5\n      memory: 256M\n"
	json := `{"id":"weather","build":{"context":"src","buildArgs":{"MODE":"production"}},"runtime":{"port":9000,"endpoints":[{"path":"/weather"},{"path":"/forecast"}],"docker":{"resources":{"cpus":0.5,"memory":"256M"}}}}`
	yamlResult, jsonResult := mcpmanifest.Parse(yaml), mcpmanifest.Parse(json)
	if len(yamlResult.Issues) != 0 || len(jsonResult.Issues) != 0 {
		t.Fatalf("YAML issues = %+v; JSON issues = %+v", yamlResult.Issues, jsonResult.Issues)
	}
	if !reflect.DeepEqual(yamlResult.Manifest, jsonResult.Manifest) {
		t.Fatalf("YAML manifest = %+v; JSON manifest = %+v", yamlResult.Manifest, jsonResult.Manifest)
	}
	if yamlResult.Manifest.Runtime.McpPath != "" || len(yamlResult.Manifest.Runtime.Endpoints) != 2 {
		t.Fatal("multi-endpoint manifest must use its declared endpoints")
	}
	if yamlResult.Manifest.Runtime.Docker.Resources.Memory != "256m" {
		t.Fatal("Docker memory normalization changed")
	}
}

func TestParseEmptyDocumentUsesSharedDefaults(t *testing.T) {
	for _, input := range []string{"", "null", "{}"} {
		result := mcpmanifest.Parse(input)
		if result.Manifest == nil || len(result.Issues) != 0 {
			t.Fatalf("Parse(%q) = %+v", input, result)
		}
		if !reflect.DeepEqual(*result.Manifest.Build, mcpmanifest.DefaultBuild()) ||
			!reflect.DeepEqual(*result.Manifest.Runtime, mcpmanifest.DefaultRuntime()) {
			t.Fatalf("Parse(%q) does not apply shared defaults", input)
		}
	}
}

func TestParseReportsAllFieldErrorsInStableOrder(t *testing.T) {
	result := mcpmanifest.Parse("id: bad id\nbuild:\n  context: ../outside\nruntime:\n  port: 0\n  mcpPath: relative\n")
	want := []string{"$.id", "$.build.context", "$.runtime.port", "$.runtime.mcpPath"}
	got := make([]string, 0, len(result.Issues))
	for _, issue := range result.Issues {
		got = append(got, issue.Path)
		if issue.Message == "" {
			t.Fatalf("empty field diagnostic: %+v", issue)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("issue paths = %v, want %v", got, want)
	}
}

func TestParseRejectsMalformedAndNonObjectDocuments(t *testing.T) {
	for _, input := range []string{"runtime: [", "42", "[]", "runtime:\n  port: 8080\n  port: 9000\n"} {
		result := mcpmanifest.Parse(input)
		if result.Manifest != nil || len(result.Issues) == 0 {
			t.Fatalf("Parse(%q) = %+v, want top-level failure", input, result)
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, input := range []string{
		"", "runtime:\n  port: 8080\n", "runtime: [", "[]",
		"id: &id weather\ndisplayName: *id\n",
		"runtime:\n  port: .nan\n", "build:\n  context: ../outside\n",
	} {
		f.Add(input)
	}
	f.Fuzz(func(t *testing.T, input string) {
		result := mcpmanifest.Parse(input)
		if result.Manifest == nil && len(result.Issues) == 0 {
			t.Fatal("failed parse must include a diagnostic")
		}
		for _, issue := range result.Issues {
			if issue.Path == "" || issue.Message == "" {
				t.Fatalf("incomplete diagnostic: %+v", issue)
			}
		}
	})
}
