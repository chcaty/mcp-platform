package contracts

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
