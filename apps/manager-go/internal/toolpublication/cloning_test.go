package toolpublication

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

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

// TestClonePublicationDeepCopiesDescriptors pins the copy depth of the cloning
// helper itself.
//
// The store now hands out a deep copy of its document, so an end-to-end test
// cannot tell whether cloneRevision is deep (it passes either way) — this one
// calls the helper directly, which is where the two notions of "copy" lived:
// cloneBindings deep-copied while cloneRevision copied the tools slice only,
// leaving every `Descriptor any` map aliased.
func TestClonePublicationDeepCopiesDescriptors(t *testing.T) {
	original := contracts.ToolPublication{
		ID: "report-tools", DisplayName: "Report tools",
		ActiveRevision: &contracts.ToolPublicationRevision{
			Revision: 1,
			Tools:    []contracts.ToolPublicationBinding{bindingFor("export_excel", "excel", "render")},
		},
		Draft: []contracts.ToolPublicationDraftBinding{},
	}

	cloned := clonePublication(original)
	cloned.ActiveRevision.Tools[0].Descriptor.(map[string]any)["name"] = "tampered"
	cloned.ActiveRevision.Tools[0].ExposedName = "tampered"

	if got := original.ActiveRevision.Tools[0].Descriptor.(map[string]any)["name"]; got != "export_excel" {
		t.Errorf("the original descriptor was mutated through the copy: %v", got)
	}
	if got := original.ActiveRevision.Tools[0].ExposedName; got != "export_excel" {
		t.Errorf("the original binding was mutated through the copy: %q", got)
	}
}
