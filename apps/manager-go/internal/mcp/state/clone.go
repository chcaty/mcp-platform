package state

import (
	"maps"
	"slices"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/jsonvalue"
	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
)

// CloneConfig separates persisted configuration from the registry's live view.
func CloneConfig(config contracts.McpServerConfig) contracts.McpServerConfig {
	clone := config
	clone.Metadata = contracts.CloneMCPMetadata(config.Metadata)
	clone.Headers = maps.Clone(config.Headers)
	clone.Args = slices.Clone(config.Args)
	clone.Env = maps.Clone(config.Env)
	if config.Authentication != nil {
		authentication := *config.Authentication
		clone.Authentication = &authentication
	}
	return clone
}

// CloneSnapshot returns a snapshot whose mutable fields share no storage with
// the registry. It preserves non-nil empty capability lists for the API.
func CloneSnapshot(snapshot ServerSnapshot) ServerSnapshot {
	clone := snapshot
	clone.Config = CloneConfig(snapshot.Config)
	clone.Tools = make([]mcpclient.Tool, len(snapshot.Tools))
	for index, tool := range snapshot.Tools {
		clone.Tools[index] = tool.Clone()
	}
	clone.Resources = make([]mcpclient.Resource, len(snapshot.Resources))
	for index, resource := range snapshot.Resources {
		clone.Resources[index] = resource
		clone.Resources[index].Meta = jsonvalue.CloneMap(resource.Meta)
	}
	clone.ResourceTemplates = make([]mcpclient.ResourceTemplate, len(snapshot.ResourceTemplates))
	for index, template := range snapshot.ResourceTemplates {
		clone.ResourceTemplates[index] = template
		clone.ResourceTemplates[index].Icons = make([]map[string]any, len(template.Icons))
		for iconIndex, icon := range template.Icons {
			clone.ResourceTemplates[index].Icons[iconIndex] = jsonvalue.CloneMap(icon)
		}
		clone.ResourceTemplates[index].Annotations = jsonvalue.CloneMap(template.Annotations)
		clone.ResourceTemplates[index].Meta = jsonvalue.CloneMap(template.Meta)
	}
	clone.Prompts = make([]mcpclient.Prompt, len(snapshot.Prompts))
	for index, prompt := range snapshot.Prompts {
		clone.Prompts[index] = prompt
		clone.Prompts[index].Arguments = slices.Clone(prompt.Arguments)
	}
	if snapshot.Protocol != nil {
		protocol := *snapshot.Protocol
		protocol.SupportedVersions = slices.Clone(snapshot.Protocol.SupportedVersions)
		protocol.ServerInfo = jsonvalue.CloneMap(snapshot.Protocol.ServerInfo)
		protocol.Capabilities = jsonvalue.CloneMap(snapshot.Protocol.Capabilities)
		protocol.Cache = maps.Clone(snapshot.Protocol.Cache)
		if snapshot.Protocol.Discover != nil {
			discover := *snapshot.Protocol.Discover
			protocol.Discover = &discover
		}
		clone.Protocol = &protocol
	}
	return clone
}
