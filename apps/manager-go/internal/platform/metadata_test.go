package platform

import "testing"

func TestValidateServerConfigMetadata(t *testing.T) {
	body := map[string]any{
		"displayName": "Weather", "transport": "http", "url": "https://weather.example.test/mcp", "enabled": true, "expose": true,
		"metadata": map[string]any{"description": " Weather ", "categories": []any{"Utilities", "Utilities"}},
	}
	config, reason := ValidateServerConfig(body)
	if reason != "" || config == nil || config.Metadata == nil || config.Metadata.Description != "Weather" || len(config.Metadata.Categories) != 1 {
		t.Fatalf("metadata config = %#v, reason = %q", config, reason)
	}
	for _, metadata := range []any{nil, "weather", map[string]any{"documentationUrl": "https://user:password@docs.example.test"}, map[string]any{"env": map[string]any{"TOKEN": "secret"}}} {
		body["metadata"] = metadata
		if config, reason := ValidateServerConfig(body); config != nil || reason == "" {
			t.Fatalf("accepted invalid metadata type %T", metadata)
		}
	}
}
