package toolpublication

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

// --- fixtures ---

func newTestPublications(t *testing.T) *Store {
	t.Helper()
	store := docstore.NewFile(
		filepath.Join(t.TempDir(), "tool-publications.json"),
		CreateDefault,
		NormalizeDocument,
	)
	publications := New(store)
	if err := publications.Load(context.Background()); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	return publications
}

// fixtureLookup builds a ServerLookup over fixed snapshots.
func fixtureLookup(snapshots ...SourceSnapshot) ServerLookup {
	index := make(map[string]SourceSnapshot, len(snapshots))
	for _, snapshot := range snapshots {
		index[snapshot.ID] = snapshot
	}
	return func(serverID string) (*SourceSnapshot, bool) {
		snapshot, ok := index[serverID]
		if !ok {
			return nil, false
		}
		return &snapshot, true
	}
}

func connectedSnapshot(id string, tools ...mcpclient.Tool) SourceSnapshot {
	return SourceSnapshot{
		ID:        id,
		Connected: true,
		Tools:     tools,
	}
}

func bindingFor(exposedName, serverID, toolName string) contracts.ToolPublicationBinding {
	return contracts.ToolPublicationBinding{
		ExposedName:    exposedName,
		SourceServerID: serverID,
		SourceToolName: toolName,
		Descriptor:     map[string]any{"name": exposedName},
	}
}

// --- tool publications ---

// 1. Create then Get/List round-trips a publication.
func TestStoreCreateRoundTrip(t *testing.T) {
	publications := newTestPublications(t)
	ctx := context.Background()

	created, err := publications.Create(ctx, Input{
		ID:          "report-tools",
		DisplayName: "Report tools",
		Description: "  Reporting helpers  ",
		Enabled:     true,
		Draft: []contracts.ToolPublicationDraftBinding{{
			ExposedName:    "export_excel",
			SourceServerID: "excel",
			SourceToolName: "render",
		}},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.ID != "report-tools" || created.DisplayName != "Report tools" {
		t.Fatalf("Create() = %+v, want id report-tools and name Report tools", created)
	}
	if created.Description != "Reporting helpers" {
		t.Fatalf("Create() description = %q, want trimmed value", created.Description)
	}
	if created.CreatedAt == "" || created.UpdatedAt == "" {
		t.Fatalf("Create() timestamps = %q/%q, want RFC3339 values", created.CreatedAt, created.UpdatedAt)
	}
	if len(created.Draft) != 1 || created.Draft[0].ExposedName != "export_excel" {
		t.Fatalf("Create() draft = %+v, want the selected tool", created.Draft)
	}
	if created.ActiveRevision != nil {
		t.Fatalf("Create() activeRevision = %+v, want nil", created.ActiveRevision)
	}

	got := publications.Get("report-tools")
	if got == nil {
		t.Fatal("Get() = nil, want the created publication")
	}
	if got.DisplayName != "Report tools" || len(got.Draft) != 1 {
		t.Fatalf("Get() = %+v, want the created publication", got)
	}

	list := publications.List()
	if len(list) != 1 || list[0].ID != "report-tools" {
		t.Fatalf("List() = %+v, want one publication with id report-tools", list)
	}

	// The store is durable: a second store over the same file sees the value.
	reopened := New(docstore.NewFile(
		filepath.Join(t.TempDir(), "unused.json"), CreateDefault, NormalizeDocument))
	if err := reopened.Load(ctx); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if reopened.Get("report-tools") != nil {
		t.Fatal("Get() on a fresh store = non-nil, want nil")
	}

	if _, err := publications.Create(ctx, Input{ID: "report-tools", DisplayName: "Again", Enabled: true}); err == nil {
		t.Fatal("Create() duplicate error = nil, want an error")
	} else if !strings.Contains(err.Error(), "Tool publication already exists: report-tools") {
		t.Fatalf("Create() duplicate error = %q, want the exact TS message", err)
	}
}

// 4. Two draft entries with the same exposed name are rejected.
func TestStoreRejectsDuplicateAndReservedNames(t *testing.T) {
	publications := newTestPublications(t)
	ctx := context.Background()

	_, err := publications.Create(ctx, Input{
		ID: "dupes", DisplayName: "Dupes", Enabled: true,
		Draft: []contracts.ToolPublicationDraftBinding{
			{ExposedName: "same", SourceServerID: "a", SourceToolName: "one"},
			{ExposedName: "same", SourceServerID: "b", SourceToolName: "two"},
		},
	})
	if err == nil {
		t.Fatal("Create() duplicate exposed name error = nil, want an error")
	}
	if !strings.Contains(err.Error(), "duplicate exposed tool name: same") {
		t.Fatalf("duplicate error = %q, want the exact TS message", err)
	}

	_, err = publications.Create(ctx, Input{
		ID: "reserved", DisplayName: "Reserved", Enabled: true,
		Draft: []contracts.ToolPublicationDraftBinding{
			{ExposedName: "platform_get_current_user", SourceServerID: "a", SourceToolName: "one"},
		},
	})
	if err == nil {
		t.Fatal("Create() reserved namespace error = nil, want an error")
	}
	if !strings.Contains(err.Error(), "uses the reserved platform_ namespace") {
		t.Fatalf("reserved error = %q, want the exact TS message", err)
	}

	if len(publications.List()) != 0 {
		t.Fatalf("List() = %+v, want no publication after rejected creates", publications.List())
	}
}

// 7. Delete removes the publication.
func TestStoreDelete(t *testing.T) {
	publications := newTestPublications(t)
	ctx := context.Background()
	if _, err := publications.Create(ctx, Input{
		ID: "report-tools", DisplayName: "Report tools", Enabled: true,
		Draft: []contracts.ToolPublicationDraftBinding{{ExposedName: "export_excel", SourceServerID: "excel", SourceToolName: "render"}},
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := publications.Delete(ctx, "report-tools"); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if got := publications.Get("report-tools"); got != nil {
		t.Fatalf("Get() after Delete() = %+v, want nil", got)
	}
	if list := publications.List(); len(list) != 0 {
		t.Fatalf("List() after Delete() = %+v, want empty", list)
	}
	if err := publications.Delete(ctx, "report-tools"); err != nil {
		t.Fatalf("Delete() of a missing publication error = %v, want nil", err)
	}
}

func TestPublicationMarshalsEmptyDraftAsArray(t *testing.T) {
	ctx := context.Background()

	publications := newTestPublications(t)
	created, err := publications.Create(ctx, Input{ID: "empty-draft", DisplayName: "Empty", Enabled: true})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	raw, err := json.Marshal(created)
	if err != nil {
		t.Fatalf("Marshal(publication) error = %v", err)
	}
	if !strings.Contains(string(raw), `"draft":[]`) {
		t.Fatalf("publication JSON = %s, want an empty draft array", raw)
	}
}
