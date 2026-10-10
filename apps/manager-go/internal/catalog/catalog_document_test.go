package catalog

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

// The catalog document's second collection was renamed from `entries` to
// `checkouts` to match the Node.js document. Reading a document written by an
// earlier Go build as empty would make every repository invisible and every
// build/deploy fail with "Unknown repository".

func TestCatalogDocumentReadsCurrentShape(t *testing.T) {
	raw := []byte(`{"version":1,"repositories":{"repo-1":{"id":"repo-1"}},
		"checkouts":{"repo-1":{"spec":{"id":"repo-1"},"error":"boom"}}}`)
	var document CatalogDocument
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(document.Checkouts) != 1 || document.Checkouts["repo-1"].Error != "boom" {
		t.Fatalf("checkouts = %+v", document.Checkouts)
	}
	if len(document.Repositories) != 1 {
		t.Fatalf("repositories = %+v", document.Repositories)
	}
}

func TestCatalogDocumentReadsLegacyCollection(t *testing.T) {
	raw := []byte(`{"version":1,"repositories":{"repo-1":{"id":"repo-1"}},
		"entries":{"repo-1":{"spec":{"id":"repo-1"},"error":"boom"}}}`)
	var document CatalogDocument
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(document.Checkouts) != 1 {
		t.Fatalf("legacy `entries` was not read: %+v", document.Checkouts)
	}
	if document.Checkouts["repo-1"].Error != "boom" {
		t.Fatalf("decoded checkout is wrong: %+v", document.Checkouts["repo-1"])
	}
}

func TestCatalogDocumentRoundTripsAsCheckouts(t *testing.T) {
	document := NewCatalogDocument()
	document.Checkouts["repo-1"] = CatalogEntry{Spec: contracts.RepositorySpec{ID: "repo-1"}}

	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"checkouts"`) {
		t.Fatalf("document is not written with the shared collection name: %s", raw)
	}
	if strings.Contains(string(raw), `"entries"`) {
		t.Fatalf("document still writes the legacy collection name: %s", raw)
	}
}
