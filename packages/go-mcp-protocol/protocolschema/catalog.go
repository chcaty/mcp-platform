// Package protocolschema validates committed MCP wire schemas without network
// access. It is shared by the extension packages to keep their JSON boundary
// and numeric behavior consistent.
package protocolschema

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/jsonschema-go/jsonschema"
)

// Catalog is an immutable collection of resolved schemas. It is safe for
// concurrent validation after New returns.
type Catalog struct {
	commit  string
	schemas map[string]map[string]*jsonschema.Resolved
}

func New(data []byte) (*Catalog, error) {
	return newCatalog(data, nil)
}

// NewWithDefinitions resolves catalog entries against the $defs of a vendored
// JSON Schema document. Resolution is offline, including for unknown references.
func NewWithDefinitions(data, definitions []byte) (*Catalog, error) {
	var document jsonschema.Schema
	if err := json.Unmarshal(definitions, &document); err != nil {
		return nil, fmt.Errorf("decode protocol definitions: %w", err)
	}
	if len(document.Defs) == 0 {
		return nil, fmt.Errorf("protocol definitions have no $defs")
	}
	return newCatalog(data, document.Defs)
}

func newCatalog(data []byte, definitions map[string]*jsonschema.Schema) (*Catalog, error) {
	var document struct {
		Commit  string                                   `json:"commit"`
		Schemas map[string]map[string]*jsonschema.Schema `json:"schemas"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("decode protocol schemas: %w", err)
	}
	if document.Commit == "" || len(document.Schemas) == 0 {
		return nil, fmt.Errorf("protocol schema catalog has no source commit or schemas")
	}
	catalog := &Catalog{commit: document.Commit, schemas: make(map[string]map[string]*jsonschema.Resolved)}
	for generation, schemas := range document.Schemas {
		resolved := make(map[string]*jsonschema.Resolved, len(schemas))
		for name, schema := range schemas {
			if schema == nil {
				return nil, fmt.Errorf("nil protocol schema %s/%s", generation, name)
			}
			if len(definitions) > 0 {
				// Each entry is a root with local #/$defs references. Sharing the
				// immutable definitions avoids rewriting the official document.
				if len(schema.Defs) > 0 {
					return nil, fmt.Errorf("protocol schema %s/%s shadows shared definitions", generation, name)
				}
				schema.Defs = definitions
			}
			// A nil loader rejects external references instead of fetching them.
			entry, err := schema.Resolve(nil)
			if err != nil {
				return nil, fmt.Errorf("resolve protocol schema %s/%s: %w", generation, name, err)
			}
			resolved[name] = entry
		}
		catalog.schemas[generation] = resolved
	}
	return catalog, nil
}

// Validate accepts decoded JSON and Go wire structs. Serialization gives both
// inputs the same representation, including json.Number exponent notation.
// Unknown schema names fail closed.
func (c *Catalog) Validate(generation, name string, value any) error {
	schema := c.schemas[generation][name]
	if schema == nil {
		return fmt.Errorf("unknown protocol schema %s/%s", generation, name)
	}
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode %s: %w", name, err)
	}
	var instance any
	if err := json.Unmarshal(data, &instance); err != nil {
		return fmt.Errorf("decode %s: %w", name, err)
	}
	if err := schema.Validate(instance); err != nil {
		return fmt.Errorf("validate %s: %w", name, err)
	}
	return nil
}

func (c *Catalog) Commit() string { return c.commit }

// Names returns a sorted copy of the schema names in a generation.
func (c *Catalog) Names(generation string) []string {
	names := make([]string, 0, len(c.schemas[generation]))
	for name := range c.schemas[generation] {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
