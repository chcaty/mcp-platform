package control

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

// The collection was renamed from `entries` to `services` to match the Node.js
// document. A document written by an earlier Go build must not decode as an
// empty catalog, because "empty catalog" means every service disappears from
// the Console rather than an error being raised.

func TestServiceCatalogDocumentReadsCurrentShape(t *testing.T) {
	raw := []byte(`{"version":1,"services":{"svc-1":{"id":"svc-1","displayName":"One"}}}`)
	var document ServiceCatalogDocument
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(document.Services) != 1 || document.Services["svc-1"].DisplayName != "One" {
		t.Fatalf("services = %+v", document.Services)
	}
}

func TestServiceCatalogDocumentReadsLegacyCollection(t *testing.T) {
	raw := []byte(`{"version":1,"entries":{"svc-1":{"id":"svc-1","displayName":"One"}}}`)
	var document ServiceCatalogDocument
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(document.Services) != 1 {
		t.Fatalf("legacy `entries` was not read: %+v", document.Services)
	}
	if document.Services["svc-1"].DisplayName != "One" {
		t.Fatalf("decoded entry is wrong: %+v", document.Services["svc-1"])
	}
}

func TestServiceCatalogDocumentRoundTripsAsServices(t *testing.T) {
	document := CreateDefaultServiceCatalog()
	document.Services["svc-1"] = contracts.McpServiceCatalogEntry{ID: "svc-1"}

	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"services"`) {
		t.Fatalf("document is not written with the shared collection name: %s", raw)
	}
	if strings.Contains(string(raw), `"entries"`) {
		t.Fatalf("document still writes the legacy collection name: %s", raw)
	}
}
