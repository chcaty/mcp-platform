// Package taskwire is the shared, versioned Tasks wire boundary. Its schema
// snapshots come from the pinned official protocol and SDK.
package taskwire

import (
	_ "embed"
	"maps"
	"sync"

	"github.com/mcp-platform/mcpprotocol/protocolschema"
)

const (
	ExtensionID               = "io.modelcontextprotocol/tasks"
	ClientCapabilitiesMetaKey = "io.modelcontextprotocol/clientCapabilities"
)

//go:embed schemas.json
var schemaData []byte

//go:embed schema-2026-07-28.json
var definitionData []byte

var catalog = sync.OnceValues(func() (*protocolschema.Catalog, error) {
	return protocolschema.NewWithDefinitions(schemaData, definitionData)
})

func Validate(generation, name string, value any) error {
	loaded, err := catalog()
	if err != nil {
		return err
	}
	return loaded.Validate(generation, name, value)
}

func SchemaNames(generation string) ([]string, error) {
	loaded, err := catalog()
	if err != nil {
		return nil, err
	}
	return loaded.Names(generation), nil
}

// HasServerCapability matches hasTaskServerCapabilityV2: the Tasks entry must
// be an empty object and every extension value must be JSON-compatible.
func HasServerCapability(capabilities map[string]any) bool {
	extensions, ok := capabilities["extensions"].(map[string]any)
	if !ok {
		return false
	}
	settings, ok := extensions[ExtensionID].(map[string]any)
	return ok && settings != nil && len(settings) == 0 && Validate("v2", "ServerTaskCapabilityEnvelopeV2Schema", capabilities) == nil
}

func HasClientCapability(params any) bool {
	object, _ := params.(map[string]any)
	meta, _ := object["_meta"].(map[string]any)
	capabilities, _ := meta[ClientCapabilitiesMetaKey].(map[string]any)
	extensions, _ := capabilities["extensions"].(map[string]any)
	settings, ok := extensions[ExtensionID].(map[string]any)
	return ok && settings != nil && len(settings) == 0
}

// WithCapability copies each changed container and preserves other declared
// capabilities and metadata, as withTaskCapabilityV2 does.
func WithCapability(params map[string]any) map[string]any {
	result := cloneObject(params)
	meta := cloneObject(result["_meta"])
	capabilities := cloneObject(meta[ClientCapabilitiesMetaKey])
	extensions := cloneObject(capabilities["extensions"])
	extensions[ExtensionID] = map[string]any{}
	capabilities["extensions"] = extensions
	meta[ClientCapabilitiesMetaKey] = capabilities
	result["_meta"] = meta
	return result
}

func cloneObject(value any) map[string]any {
	object, _ := value.(map[string]any)
	if object == nil {
		return map[string]any{}
	}
	return maps.Clone(object)
}
