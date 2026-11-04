package market

import (
	"slices"
	"strings"

	"github.com/mcp-platform/contracts"
)

func summarizeCapabilities(snapshot *contracts.McpCapabilitySnapshot) contracts.MarketCapabilities {
	tools, apps, playground := map[string]bool{}, map[string]bool{}, map[string]bool{}
	resources, prompts := map[string]bool{}, map[string]bool{}
	collectToolCapabilities(snapshot.Tools, tools, apps, playground)
	collectCapabilities(resources, snapshot.Resources, "uri")
	collectCapabilities(prompts, snapshot.Prompts, "name")
	return contracts.MarketCapabilities{Known: true, Tools: len(tools), Apps: len(apps), PlaygroundTools: len(playground), Resources: len(resources), Prompts: len(prompts)}
}

func collectToolCapabilities(values []any, tools, apps, playground map[string]bool) {
	for _, value := range values {
		name, _ := value.(string)
		var meta map[string]any
		if descriptor, ok := value.(map[string]any); ok {
			name, _ = descriptor["name"].(string)
			meta, _ = descriptor["_meta"].(map[string]any)
		}
		if name == "" {
			continue
		}
		tools[name] = true
		switch {
		case appResourceURI(meta) != "":
			apps[name] = true
		case !appOnly(meta):
			playground[name] = true
		}
	}
}

// Match the existing Console helper: an invalid explicit MCP Apps URI does not
// silently fall back to a different compatibility declaration.
func appResourceURI(meta map[string]any) string {
	ui, _ := meta["ui"].(map[string]any)
	value, present := ui["resourceUri"]
	if !present {
		value, present = meta["ui/resourceUri"]
	}
	if !present {
		value = meta["openai/outputTemplate"]
	}
	uri, _ := value.(string)
	if strings.HasPrefix(uri, "ui://") {
		return uri
	}
	return ""
}

func appOnly(meta map[string]any) bool {
	ui, _ := meta["ui"].(map[string]any)
	switch visibility := ui["visibility"].(type) {
	case []any:
		var app, model bool
		for _, value := range visibility {
			app = app || value == "app"
			model = model || value == "model"
		}
		return app && !model
	case []string:
		return slices.Contains(visibility, "app") && !slices.Contains(visibility, "model")
	}
	return meta["openai/visibility"] == "private"
}
