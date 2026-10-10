package mcpapps

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestToolMetadataNormalization(t *testing.T) {
	for _, test := range []struct {
		name       string
		meta, want map[string]any
	}{
		{"empty legacy", map[string]any{"ui": map[string]any{"resourceUri": "ui://app/a"}, LegacyResourceURIKey: ""}, map[string]any{"ui": map[string]any{"resourceUri": "ui://app/a"}, LegacyResourceURIKey: "ui://app/a"}},
		{"empty nested", map[string]any{"ui": map[string]any{"resourceUri": "", "visibility": []string{"app"}}, LegacyResourceURIKey: "ui://app/a"}, map[string]any{"ui": map[string]any{"resourceUri": "ui://app/a", "visibility": []string{"app"}}, LegacyResourceURIKey: "ui://app/a"}},
		{"conflict", map[string]any{"ui": map[string]any{"resourceUri": "ui://app/a"}, LegacyResourceURIKey: "ui://app/b"}, map[string]any{"ui": map[string]any{"resourceUri": "ui://app/a"}, LegacyResourceURIKey: "ui://app/b"}},
		{"no resource", map[string]any{"ui": map[string]any{"visibility": []string{"app"}}}, map[string]any{"ui": map[string]any{"visibility": []string{"app"}}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			before, err := json.Marshal(test.meta)
			if err != nil {
				t.Fatal(err)
			}
			if got := NormalizeToolMeta(test.meta); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("normalized=%v want=%v", got, test.want)
			}
			after, err := json.Marshal(test.meta)
			if err != nil {
				t.Fatal(err)
			}
			if string(before) != string(after) {
				t.Fatal("caller metadata was mutated")
			}
		})
	}
}

func TestToolMetaEmptyVisibilityIsPreserved(t *testing.T) {
	encoded, err := json.Marshal(ToolMeta{Visibility: []Visibility{}})
	if err != nil || string(encoded) != `{"visibility":[]}` {
		t.Fatalf("empty visibility=%s err=%v", encoded, err)
	}
	if err := ValidateWire("McpUiToolMetaSchema", ToolMeta{Visibility: []Visibility{}}); err != nil {
		t.Fatal(err)
	}
	if err := ValidateWire("McpUiToolMetaSchema", map[string]any{"csp": map[string]any{}}); err == nil {
		t.Fatal("tool CSP accepted by schema")
	}
}
