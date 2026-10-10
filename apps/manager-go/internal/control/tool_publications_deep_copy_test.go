package control

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

// staticPublicationStore is a StateStore that hands out the very document it was
// built with — no defensive copy — so a test can see whether a projection aliases
// the stored document. The production DocStore deep-copies, so this stub is
// stricter than the real store: it is what makes a missing copy in the projection
// observable.
type staticPublicationStore struct {
	document PublicationsDocument
}

func (s staticPublicationStore) Load(context.Context) (PublicationsDocument, error) {
	return s.document, nil
}

func (s staticPublicationStore) Get() PublicationsDocument { return s.document }

func (s staticPublicationStore) Mutate(context.Context, func(*PublicationsDocument) error) (PublicationsDocument, error) {
	return s.document, nil
}

func (s staticPublicationStore) Loaded() bool { return true }

// TestActiveRoutesDeepCopiesDescriptors pins the copy depth of a projected route.
//
// ActiveRoutes copied the binding slice only, so every binding's `Descriptor any`
// — the JSON object the data plane routes on — stayed shared with the document it
// was projected from: a caller editing a route's descriptor in place changed
// control-plane state without persisting it.
func TestActiveRoutesDeepCopiesDescriptors(t *testing.T) {
	descriptor := map[string]any{
		"name":        "export_excel",
		"inputSchema": map[string]any{"type": "object"},
	}
	document := PublicationsDocument{Version: 1, Publications: map[string]contracts.ToolPublication{
		"report-tools": {
			ID: "report-tools", DisplayName: "Report tools", Enabled: true,
			ActiveRevision: &contracts.ToolPublicationRevision{
				Revision: 3,
				Tools: []contracts.ToolPublicationBinding{{
					ExposedName:    "export_excel",
					SourceServerID: "excel",
					SourceToolName: "render",
					Descriptor:     descriptor,
				}},
			},
		},
	}}
	publications := NewToolPublications(staticPublicationStore{document: document})

	routes := publications.ActiveRoutes()
	route, ok := routes["report-tools"]
	if !ok {
		t.Fatalf("ActiveRoutes() = %+v, want the enabled published route", routes)
	}
	if route.Revision != 3 || route.DisplayName != "Report tools" || len(route.Tools) != 1 {
		t.Fatalf("route = %+v, want the active revision", route)
	}

	cloned, ok := route.Tools[0].Descriptor.(map[string]any)
	if !ok {
		t.Fatalf("route descriptor = %T, want a JSON object", route.Tools[0].Descriptor)
	}
	cloned["name"] = "tampered"
	nested, ok := cloned["inputSchema"].(map[string]any)
	if !ok {
		t.Fatalf("route descriptor inputSchema = %T, want a JSON object", cloned["inputSchema"])
	}
	nested["type"] = "tampered"

	if got := descriptor["name"]; got != "export_excel" {
		t.Errorf("the stored descriptor was mutated through the route: %v", got)
	}
	if got := descriptor["inputSchema"].(map[string]any)["type"]; got != "object" {
		t.Errorf("the stored nested descriptor was mutated through the route: %v", got)
	}
}

// TestActiveRoutesMarshalsAnEmptyToolListAsAnArray pins the wire shape: a
// published revision with no tools must project to `"tools": []`, never
// `"tools": null`.
func TestActiveRoutesMarshalsAnEmptyToolListAsAnArray(t *testing.T) {
	document := PublicationsDocument{Version: 1, Publications: map[string]contracts.ToolPublication{
		"empty-tools": {
			ID: "empty-tools", DisplayName: "Empty tools", Enabled: true,
			ActiveRevision: &contracts.ToolPublicationRevision{Revision: 1},
		},
	}}
	publications := NewToolPublications(staticPublicationStore{document: document})

	route := publications.ActiveRoutes()["empty-tools"]
	if route.Tools == nil {
		t.Fatal("route Tools = nil, want an empty slice")
	}
	encoded, err := json.Marshal(route)
	if err != nil {
		t.Fatalf("marshal route: %v", err)
	}
	if !strings.Contains(string(encoded), `"tools":[]`) {
		t.Errorf("route = %s, want an empty tools array rather than null", encoded)
	}
}

// TestCloneRevisionKeepsAnEmptyToolListMarshallingAsAnArray pins the sibling
// helper's documented contract for Tools: the copies are always non-nil so an
// empty collection marshals as [] (clonePublication already guarantees it for
// Draft).
func TestCloneRevisionKeepsAnEmptyToolListMarshallingAsAnArray(t *testing.T) {
	// A revision loaded from a document that omitted (or nulled) `tools`.
	cloned := cloneRevision(contracts.ToolPublicationRevision{Revision: 1})
	if cloned.Tools == nil {
		t.Fatal("cloneRevision().Tools = nil, want an empty slice")
	}
	encoded, err := json.Marshal(cloned)
	if err != nil {
		t.Fatalf("marshal revision: %v", err)
	}
	if !strings.Contains(string(encoded), `"tools":[]`) {
		t.Errorf("revision = %s, want an empty tools array rather than null", encoded)
	}

	// The publication copy goes through the same helper.
	publication := clonePublication(contracts.ToolPublication{
		ID:             "report-tools",
		ActiveRevision: &contracts.ToolPublicationRevision{Revision: 1},
	})
	if publication.ActiveRevision == nil || publication.ActiveRevision.Tools == nil {
		t.Fatalf("clonePublication() = %+v, want a non-nil empty Tools slice", publication)
	}
	encoded, err = json.Marshal(publication.ActiveRevision)
	if err != nil {
		t.Fatalf("marshal cloned revision: %v", err)
	}
	if !strings.Contains(string(encoded), `"tools":[]`) {
		t.Errorf("cloned revision = %s, want an empty tools array rather than null", encoded)
	}
}
