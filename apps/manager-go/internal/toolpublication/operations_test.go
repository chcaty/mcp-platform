package toolpublication

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
)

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
	document := Document{Version: 1, Publications: map[string]contracts.ToolPublication{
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
	publications := New(staticPublicationStore{document: document})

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
	document := Document{Version: 1, Publications: map[string]contracts.ToolPublication{
		"empty-tools": {
			ID: "empty-tools", DisplayName: "Empty tools", Enabled: true,
			ActiveRevision: &contracts.ToolPublicationRevision{Revision: 1},
		},
	}}
	publications := New(staticPublicationStore{document: document})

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

// 5. Activate twice produces revisions 1 then 2, with the first preserved as
// PreviousRevision.
func TestStoreActivateKeepsImmutableRevisions(t *testing.T) {
	publications := newTestPublications(t)
	ctx := context.Background()
	if _, err := publications.Create(ctx, Input{
		ID: "report-tools", DisplayName: "Report tools", Enabled: true,
		Draft: []contracts.ToolPublicationDraftBinding{{
			ExposedName: "export_excel", SourceServerID: "excel", SourceToolName: "render",
		}},
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	first, err := publications.Activate(ctx, *publications.Get("report-tools"), []contracts.ToolPublicationBinding{
		bindingFor("export_excel", "excel", "render"),
	})
	if err != nil {
		t.Fatalf("Activate() error = %v", err)
	}
	if first.ActiveRevision == nil || first.ActiveRevision.Revision != 1 {
		t.Fatalf("first ActiveRevision = %+v, want revision 1", first.ActiveRevision)
	}
	if first.PreviousRevision != nil {
		t.Fatalf("first PreviousRevision = %+v, want nil", first.PreviousRevision)
	}
	if first.ActiveRevision.PublishedAt == "" {
		t.Fatal("ActiveRevision.PublishedAt = empty, want RFC3339")
	}

	second, err := publications.Activate(ctx, *first, []contracts.ToolPublicationBinding{
		bindingFor("export_excel", "excel", "render_v2"),
	})
	if err != nil {
		t.Fatalf("second Activate() error = %v", err)
	}
	if second.ActiveRevision == nil || second.ActiveRevision.Revision != 2 {
		t.Fatalf("second ActiveRevision = %+v, want revision 2", second.ActiveRevision)
	}
	if second.ActiveRevision.Tools[0].SourceToolName != "render_v2" {
		t.Fatalf("second revision tools = %+v, want the new binding", second.ActiveRevision.Tools)
	}
	if second.PreviousRevision == nil {
		t.Fatal("second PreviousRevision = nil, want the first revision")
	}
	if second.PreviousRevision.Revision != 1 || second.PreviousRevision.PublishedAt != first.ActiveRevision.PublishedAt {
		t.Fatalf("PreviousRevision = %+v, want the preserved first revision", second.PreviousRevision)
	}
	if second.PreviousRevision.Tools[0].SourceToolName != "render" {
		t.Fatalf("PreviousRevision tools = %+v, want the original binding", second.PreviousRevision.Tools)
	}
	if second.UpdatedAt != second.ActiveRevision.PublishedAt {
		t.Fatalf("UpdatedAt = %q, want the publication timestamp %q", second.UpdatedAt, second.ActiveRevision.PublishedAt)
	}

	// A published revision is never mutated in place: mutating the slice the
	// caller passed must not change the stored revision.
	tools := []contracts.ToolPublicationBinding{bindingFor("export_excel", "excel", "third")}
	third, err := publications.Activate(ctx, *second, tools)
	if err != nil {
		t.Fatalf("third Activate() error = %v", err)
	}
	tools[0].SourceToolName = "mutated"
	if third.ActiveRevision.Tools[0].SourceToolName != "third" {
		t.Fatalf("stored revision = %+v, want an immutable copy", third.ActiveRevision.Tools)
	}

	if _, err := publications.Activate(ctx, *third, nil); err == nil {
		t.Fatal("Activate() with no tools error = nil, want an error")
	} else if !strings.Contains(err.Error(), "A publication must contain at least one tool") {
		t.Fatalf("empty activate error = %q, want the exact TS message", err)
	}
	if _, err := publications.Activate(ctx, contracts.ToolPublication{ID: "ghost"}, []contracts.ToolPublicationBinding{bindingFor("x", "a", "b")}); err == nil {
		t.Fatal("Activate() unknown publication error = nil, want an error")
	} else if !strings.Contains(err.Error(), "Unknown tool publication: ghost") {
		t.Fatalf("unknown publication error = %q, want the exact TS message", err)
	}
}

// 6. ActiveRoutes omits a disabled publication.
func TestStoreActiveRoutesSkipsDisabled(t *testing.T) {
	publications := newTestPublications(t)
	ctx := context.Background()

	if _, err := publications.Create(ctx, Input{
		ID: "enabled-tools", DisplayName: "Enabled tools", Enabled: true,
		Draft: []contracts.ToolPublicationDraftBinding{{ExposedName: "one", SourceServerID: "a", SourceToolName: "one"}},
	}); err != nil {
		t.Fatalf("Create(enabled) error = %v", err)
	}
	if _, err := publications.Create(ctx, Input{
		ID: "disabled-tools", DisplayName: "Disabled tools", Enabled: false,
		Draft: []contracts.ToolPublicationDraftBinding{{ExposedName: "two", SourceServerID: "b", SourceToolName: "two"}},
	}); err != nil {
		t.Fatalf("Create(disabled) error = %v", err)
	}
	// No revision yet: omitted even though the publication is enabled.
	if _, err := publications.Create(ctx, Input{
		ID: "unpublished", DisplayName: "Unpublished", Enabled: true,
		Draft: []contracts.ToolPublicationDraftBinding{{ExposedName: "three", SourceServerID: "c", SourceToolName: "three"}},
	}); err != nil {
		t.Fatalf("Create(unpublished) error = %v", err)
	}

	if _, err := publications.Activate(ctx, *publications.Get("enabled-tools"), []contracts.ToolPublicationBinding{bindingFor("one", "a", "one")}); err != nil {
		t.Fatalf("Activate(enabled) error = %v", err)
	}
	if _, err := publications.Activate(ctx, *publications.Get("disabled-tools"), []contracts.ToolPublicationBinding{bindingFor("two", "b", "two")}); err != nil {
		t.Fatalf("Activate(disabled) error = %v", err)
	}

	routes := publications.ActiveRoutes()
	if len(routes) != 1 {
		t.Fatalf("ActiveRoutes() = %+v, want only the enabled published route", routes)
	}
	route, ok := routes["enabled-tools"]
	if !ok {
		t.Fatalf("ActiveRoutes() = %+v, want the enabled-tools route", routes)
	}
	if route.DisplayName != "Enabled tools" || route.Revision != 1 || len(route.Tools) != 1 {
		t.Fatalf("route = %+v, want the active revision", route)
	}
	if _, ok := routes["disabled-tools"]; ok {
		t.Fatal("ActiveRoutes() contains disabled-tools, want it omitted")
	}
	if _, ok := routes["unpublished"]; ok {
		t.Fatal("ActiveRoutes() contains unpublished, want it omitted")
	}

	// Disabling an already published publication removes its route.
	disabled := false
	if _, err := publications.Update(ctx, "enabled-tools", Input{
		DisplayName: "Enabled tools", Enabled: disabled,
		Draft: []contracts.ToolPublicationDraftBinding{{ExposedName: "one", SourceServerID: "a", SourceToolName: "one"}},
	}); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if routes := publications.ActiveRoutes(); len(routes) != 0 {
		t.Fatalf("ActiveRoutes() = %+v, want no route after disabling", routes)
	}
	if got := publications.Get("enabled-tools"); got == nil || got.ActiveRevision == nil || got.ActiveRevision.Revision != 1 {
		t.Fatalf("Update() must not drop the published revision: %+v", got)
	}
}

func TestActivateRejectsDraftChangedSinceResolution(t *testing.T) {
	for _, change := range []string{"edit", "delete-and-recreate"} {
		t.Run(change, func(t *testing.T) {
			ctx := t.Context()
			store := newTestPublications(t)
			input := Input{ID: "pub", DisplayName: "Tools", Enabled: true, Draft: []contracts.ToolPublicationDraftBinding{
				{ExposedName: "echo", SourceServerID: "allowed", SourceToolName: "echo"},
			}}
			expected, err := store.Create(ctx, input)
			if err != nil {
				t.Fatal(err)
			}
			tools := []contracts.ToolPublicationBinding{bindingFor("echo", "allowed", "echo")}
			if change == "edit" {
				input.Draft[0].SourceServerID = "other"
				_, err = store.Update(ctx, input.ID, input)
			} else {
				if err := store.Delete(ctx, input.ID); err != nil {
					t.Fatal(err)
				}
				_, err = store.Create(ctx, input)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.Activate(ctx, *expected, tools); err == nil {
				t.Fatal("published a draft resolved before the change")
			}
			if got := store.Get(input.ID); got == nil || got.ActiveRevision != nil || got.Draft[0] != input.Draft[0] {
				t.Fatalf("conflicted publish changed the publication: %+v", got)
			}
		})
	}
}

// TestStoreReturnedRevisionsShareNothingWithTheStore pins the copy
// depth of a returned publication.
//
// cloneRevision used to copy the tools slice only, so every `Descriptor any` map
// stayed shared with the stored document: a caller editing a descriptor in place
// changed control-plane state without persisting it (and without any write to
// race). cloneBindings in the same file was already a deep copy.
func TestStoreReturnedRevisionsShareNothingWithTheStore(t *testing.T) {
	publications := newTestPublications(t)
	ctx := context.Background()
	if _, err := publications.Create(ctx, Input{
		ID: "report-tools", DisplayName: "Report tools", Enabled: true,
		Draft: []contracts.ToolPublicationDraftBinding{{
			ExposedName: "export_excel", SourceServerID: "excel", SourceToolName: "render",
		}},
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := publications.Activate(ctx, *publications.Get("report-tools"), []contracts.ToolPublicationBinding{
		bindingFor("export_excel", "excel", "render"),
	}); err != nil {
		t.Fatalf("Activate() error = %v", err)
	}

	// Edit everything a returned revision points at.
	returned := publications.Get("report-tools")
	if returned == nil || returned.ActiveRevision == nil {
		t.Fatalf("Get() = %+v, want an active revision", returned)
	}
	descriptor, ok := returned.ActiveRevision.Tools[0].Descriptor.(map[string]any)
	if !ok {
		t.Fatalf("Descriptor = %T, want a JSON object", returned.ActiveRevision.Tools[0].Descriptor)
	}
	descriptor["name"] = "tampered"
	returned.ActiveRevision.Tools[0].ExposedName = "tampered"

	// The store must be untouched, and a fresh read must show the original.
	fresh := publications.Get("report-tools")
	if fresh == nil || fresh.ActiveRevision == nil {
		t.Fatalf("second Get() = %+v, want an active revision", fresh)
	}
	if got := fresh.ActiveRevision.Tools[0].ExposedName; got != "export_excel" {
		t.Errorf("stored ExposedName = %q, want it unchanged", got)
	}
	storedDescriptor, _ := fresh.ActiveRevision.Tools[0].Descriptor.(map[string]any)
	if got := storedDescriptor["name"]; got != "export_excel" {
		t.Errorf("stored Descriptor[name] = %v, want it unchanged", got)
	}

	// List() goes through the same copy.
	listed := publications.List()
	listed[0].ActiveRevision.Tools[0].Descriptor.(map[string]any)["name"] = "listed-tamper"
	if freshAgain := publications.Get("report-tools"); freshAgain.ActiveRevision.Tools[0].Descriptor.(map[string]any)["name"] != "export_excel" {
		t.Error("List() handed out a descriptor aliasing the store")
	}
}
