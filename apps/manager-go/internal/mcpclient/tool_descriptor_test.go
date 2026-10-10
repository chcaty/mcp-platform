package mcpclient

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestToolDescriptorPreservesPublicationFields(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		json string
	}{
		{name: "optional fields absent", json: `{"name":"weather","inputSchema":{"type":"object"}}`},
		{name: "empty and null fields", json: `{"name":"weather","description":"","inputSchema":{},"outputSchema":null,"annotations":{},"_meta":{}}`},
		{name: "null scalar fields", json: `{"name":"weather","title":null,"description":null,"inputSchema":{"type":"object"}}`},
		{name: "unknown extensions", json: `{"name":"weather","title":"Weather","inputSchema":{"type":"object"},"annotations":{"readOnlyHint":true},"icons":[{"src":"https://example.test/icon.svg"}],"x-extension":{"mode":"forecast"},"_meta":{"ui":{"resourceUri":"ui://weather"}}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var tool Tool
			if err := json.Unmarshal([]byte(tt.json), &tool); err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(tool)
			if err != nil {
				t.Fatal(err)
			}
			var want, got map[string]any
			if err := json.Unmarshal([]byte(tt.json), &want); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(encoded, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("descriptor changed: got %s, want %s", encoded, tt.json)
			}
			alias := tool
			alias.Name = "published-weather"
			encoded, err = json.Marshal(alias)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(encoded, &got); err != nil {
				t.Fatal(err)
			}
			want["name"] = alias.Name
			if !reflect.DeepEqual(got, want) || tool.Name != "weather" {
				t.Fatalf("publication alias lost metadata or changed source: %s", encoded)
			}
		})
	}
}
