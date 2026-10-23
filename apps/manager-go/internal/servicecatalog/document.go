package servicecatalog

import (
	"encoding/json"

	"github.com/mcp-platform/contracts"
)

// Document is the persisted unified catalog.
type Document struct {
	// Version is the document schema version; it is always 1.
	Version int `json:"version"`
	// Services holds every cataloged service, keyed by service id. The field
	// and JSON name match the Node.js implementation (`services`), so a document
	// written by either is read by the other.
	Services map[string]contracts.McpServiceCatalogEntry `json:"services"`
}

// UnmarshalJSON also accepts the legacy `entries` collection.
//
// The collection was renamed to `services` to match the Node.js document shape;
// a document written by an earlier Go build must not silently decode as empty,
// so the old key is read when the new one is absent.
func (d *Document) UnmarshalJSON(data []byte) error {
	var raw struct {
		Version  int                                         `json:"version"`
		Services map[string]contracts.McpServiceCatalogEntry `json:"services"`
		Entries  map[string]contracts.McpServiceCatalogEntry `json:"entries"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	d.Version = raw.Version
	d.Services = raw.Services
	if d.Services == nil {
		d.Services = raw.Entries
	}
	return nil
}

// CreateDefault returns the empty catalog document.
func CreateDefault() Document {
	return Document{Version: 1, Services: map[string]contracts.McpServiceCatalogEntry{}}
}

// NormalizeDocument repairs a decoded document, forcing the schema
// version and a non-nil entry map.
func NormalizeDocument(value Document) Document {
	if value.Services == nil {
		value.Services = map[string]contracts.McpServiceCatalogEntry{}
	}
	value.Version = 1
	return value
}
