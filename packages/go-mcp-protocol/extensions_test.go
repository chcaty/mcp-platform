package mcpprotocol

import "testing"

func TestInspectExtensionDeclarationsKeepsUnknownExtensions(t *testing.T) {
	valid := map[string]any{"extensions": map[string]any{
		"io.modelcontextprotocol/tasks": map[string]any{},
		"vendor/future":                 map[string]any{"version": "9"},
	}}
	if issues := InspectExtensionDeclarations(valid); len(issues) != 0 {
		t.Fatalf("valid known and unknown extensions = %+v", issues)
	}
	if issues := InspectExtensionDeclarations(map[string]any{}); len(issues) != 0 {
		t.Fatalf("absent optional extensions = %+v", issues)
	}
	if issues := InspectExtensionDeclarations(map[string]any{"extensions": nil}); len(issues) != 1 || issues[0].Code != "extensions-object" {
		t.Fatalf("malformed container = %+v", issues)
	}
	issues := InspectExtensionDeclarations(map[string]any{"extensions": map[string]any{
		"bad-id": nil,
	}})
	if len(issues) != 2 || issues[0].Code != "extension-id" || issues[1].Code != "extension-settings" {
		t.Fatalf("malformed identifier and settings = %+v", issues)
	}
}

func TestExtensionIdentifierMatchesPrefixedMetaKeyRules(t *testing.T) {
	for _, id := range []string{"io.modelcontextprotocol/tasks", "com.example/some-extension_v2", "vendor/a.b", "vendor/"} {
		if !validExtensionID(id) {
			t.Errorf("valid extension identifier rejected: %q", id)
		}
	}
	for _, id := range []string{"tasks", "/tasks", "1vendor/tasks", "vendor./tasks", "vendor-/tasks", "vendor/a/b", "vendor/-task", "vendor/task_", "vendor/t ask"} {
		if validExtensionID(id) {
			t.Errorf("invalid extension identifier accepted: %q", id)
		}
	}
}
