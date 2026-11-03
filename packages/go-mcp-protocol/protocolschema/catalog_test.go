package protocolschema

import "testing"

func TestCatalogVendoredDefinitions(t *testing.T) {
	definitions := []byte(`{"$defs":{"Task":{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}}}`)
	catalog, err := NewWithDefinitions([]byte(`{"commit":"pinned","schemas":{"v2":{"TaskSchema":{"$ref":"#/$defs/Task"}}}}`), definitions)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Validate("v2", "TaskSchema", map[string]any{"id": "task"}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Validate("v2", "TaskSchema", map[string]any{"id": 1}); err == nil {
		t.Fatal("reference did not enforce the vendored definition")
	}
	for _, ref := range []string{"#/$defs/Missing", "https://example.invalid/task.json"} {
		data := []byte(`{"commit":"pinned","schemas":{"v2":{"TaskSchema":{"$ref":"` + ref + `"}}}}`)
		if _, err := NewWithDefinitions(data, definitions); err == nil {
			t.Fatalf("unresolvable reference %q did not fail closed", ref)
		}
	}
}
