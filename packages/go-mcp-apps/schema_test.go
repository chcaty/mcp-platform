package mcpapps

import (
	"encoding/json"
	"os"
	"testing"
)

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

func TestOfficialSchemaAcceptance(t *testing.T) {
	data, err := os.ReadFile("testdata/upstream-schema-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var snapshot struct {
		Commit string
		Cases  []struct {
			Schema, Label string
			Value         any
			Valid         bool
		}
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Commit != "82221c0c8ce7661efa6771c9d461511b1650495f" {
		t.Fatal("unexpected upstream commit", snapshot.Commit)
	}
	covered := map[string]bool{}
	for _, test := range snapshot.Cases {
		t.Run(test.Schema+"/"+test.Label, func(t *testing.T) {
			err := ValidateWire(test.Schema, test.Value)
			if (err == nil) != test.Valid {
				t.Fatalf("valid=%v, official=%v: %v", err == nil, test.Valid, err)
			}
		})
		covered[test.Schema] = true
	}
	names, err := WireSchemaNames()
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 39 {
		t.Fatalf("Apps schemas=%d, want 39", len(names))
	}
	for _, name := range names {
		if !covered[name] {
			t.Errorf("no official acceptance cases for %s", name)
		}
	}
}
