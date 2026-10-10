package mcpapps

import (
	_ "embed"
	"sync"

	"github.com/mcp-platform/mcpprotocol/protocolschema"
)

//go:embed schemas.json
var schemaData []byte

var catalog = sync.OnceValues(func() (*protocolschema.Catalog, error) {
	return protocolschema.New(schemaData)
})

// ValidateWire validates any exported Apps protocol schema using the official
// SDK's input acceptance rules. It preserves the caller's value.
func ValidateWire(name string, value any) error {
	loaded, err := catalog()
	if err != nil {
		return err
	}
	return loaded.Validate("ui", name, value)
}

func WireSchemaNames() ([]string, error) {
	loaded, err := catalog()
	if err != nil {
		return nil, err
	}
	return loaded.Names("ui"), nil
}
