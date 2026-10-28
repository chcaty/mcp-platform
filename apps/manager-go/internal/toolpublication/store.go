package toolpublication

import (
	"context"
	"log/slog"
	"sort"

	"github.com/mcp-platform/contracts"
	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

// This file ports the removed apps/manager/src/tool-publications.ts (plus the request
// shapes of http/tool-publication-routes.ts) to Go. The store is Manager-owned:
// it never talks to a downstream MCP server, it only projects the capability
// descriptors observed through the Gateway.

// Document is the persisted publication state.
type Document struct {
	// Version is the document schema version; it is always 1.
	Version int `json:"version"`
	// Publications holds every authored publication, keyed by publication id.
	Publications map[string]contracts.ToolPublication `json:"publications"`
}

// CreateDefault returns the empty publication document.
func CreateDefault() Document {
	return Document{Version: 1, Publications: map[string]contracts.ToolPublication{}}
}

// NormalizeDocument repairs a decoded document, forcing the schema
// version and a non-nil publication map.
func NormalizeDocument(value Document) Document {
	if value.Publications == nil {
		value.Publications = map[string]contracts.ToolPublication{}
	}
	value.Version = 1
	return value
}

// Input is a create/update request body. Mirrors the TS
// ToolPublicationInput.
//
// Enabled is authoritative: a Go bool cannot distinguish "field omitted" from
// "false", so callers that want the TypeScript default of true for an omitted
// `enabled` field must set it before calling Create or Update.
type Input struct {
	// ID is the publication id; it is required on Create and ignored on Update.
	ID string
	// DisplayName is the human-readable publication name; it is required.
	DisplayName string
	// Description is an optional presentation-only description.
	Description string
	// Enabled controls whether the publication contributes a Gateway route.
	Enabled bool
	// Draft is the selected source tools, before resolution.
	Draft []contracts.ToolPublicationDraftBinding
}

// SourceSnapshot is the capability data a publication needs from the registry.
// The control plane adapts its full server snapshot at this boundary.
type SourceSnapshot struct {
	ID        string
	Connected bool
	Tools     []mcpclient.Tool
}

// ServerLookup resolves a server id to its publication source.
type ServerLookup func(serverID string) (*SourceSnapshot, bool)

// Store is the Manager-owned publication store.
type Store struct {
	store statestore.Store[Document]
}

// New wraps a state store with the publication semantics.
func New(store statestore.Store[Document]) *Store {
	return &Store{store: store}
}

// Load reads the persisted document. It must be called before any mutating call.
func (p *Store) Load(ctx context.Context) error {
	document, err := p.store.Load(ctx)
	if err != nil {
		return err
	}
	slog.Debug("tool publications loaded", "count", len(document.Publications))
	return nil
}

// List returns every publication sorted by id.
func (p *Store) List() []contracts.ToolPublication {
	document := p.store.Get()
	publications := make([]contracts.ToolPublication, 0, len(document.Publications))
	for _, publication := range document.Publications {
		publications = append(publications, clonePublication(publication))
	}
	sort.Slice(publications, func(left, right int) bool {
		return publications[left].ID < publications[right].ID
	})
	return publications
}

// Get returns one publication, or nil when the id is unknown.
func (p *Store) Get(id string) *contracts.ToolPublication {
	publication, ok := p.store.Get().Publications[id]
	if !ok {
		return nil
	}
	cloned := clonePublication(publication)
	return &cloned
}
