package control

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/mcpclient"
)

// --- fixtures ---

func newTestPublications(t *testing.T) *ToolPublications {
	t.Helper()
	store := database.NewFileDocStore(
		filepath.Join(t.TempDir(), "tool-publications.json"),
		CreateDefaultPublications,
		NormalizePublicationsDocument,
	)
	publications := NewToolPublications(store)
	if err := publications.Load(context.Background()); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	return publications
}

func newTestServiceCatalog(t *testing.T) *ServiceCatalog {
	t.Helper()
	store := database.NewFileDocStore(
		filepath.Join(t.TempDir(), "service-catalog.json"),
		CreateDefaultServiceCatalog,
		NormalizeServiceCatalogDocument,
	)
	catalog := NewServiceCatalog(store)
	if err := catalog.Load(context.Background()); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	return catalog
}

// fixtureLookup builds a ServerLookup over fixed snapshots.
func fixtureLookup(snapshots ...ServerSnapshot) ServerLookup {
	index := make(map[string]ServerSnapshot, len(snapshots))
	for _, snapshot := range snapshots {
		index[snapshot.ID] = snapshot
	}
	return func(serverID string) (*ServerSnapshot, bool) {
		snapshot, ok := index[serverID]
		if !ok {
			return nil, false
		}
		return &snapshot, true
	}
}

func connectedSnapshot(id string, tools ...mcpclient.Tool) ServerSnapshot {
	return ServerSnapshot{
		ID:     id,
		Status: ServerConnected,
		Config: contracts.McpServerConfig{DisplayName: id, Transport: "http", URL: "http://" + id + "/mcp", Enabled: true},
		Tools:  tools,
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
func TestToolPublicationsCreateRoundTrip(t *testing.T) {
	publications := newTestPublications(t)
	ctx := context.Background()

	created, err := publications.Create(ctx, PublicationInput{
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
	reopened := NewToolPublications(database.NewFileDocStore(
		filepath.Join(t.TempDir(), "unused.json"), CreateDefaultPublications, NormalizePublicationsDocument))
	if err := reopened.Load(ctx); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if reopened.Get("report-tools") != nil {
		t.Fatal("Get() on a fresh store = non-nil, want nil")
	}

	if _, err := publications.Create(ctx, PublicationInput{ID: "report-tools", DisplayName: "Again", Enabled: true}); err == nil {
		t.Fatal("Create() duplicate error = nil, want an error")
	} else if !strings.Contains(err.Error(), "Tool publication already exists: report-tools") {
		t.Fatalf("Create() duplicate error = %q, want the exact TS message", err)
	}
}

// 2. ResolvePublicationBindings resolves a draft against a fake ServerLookup
// and computes a stable DescriptorSHA256.
func TestResolvePublicationBindingsHashesSourceDescriptor(t *testing.T) {
	sourceTool := mcpclient.Tool{
		Name:        "render",
		Description: "Render a report",
		InputSchema: map[string]any{"type": "object"},
	}
	lookup := fixtureLookup(connectedSnapshot("excel", sourceTool))
	publication := contracts.ToolPublication{
		ID: "report-tools",
		Draft: []contracts.ToolPublicationDraftBinding{{
			ExposedName:    "export_excel",
			SourceServerID: "excel",
			SourceToolName: "render",
			Title:          "Export Excel",
			Description:    "Export the report",
		}},
	}

	bindings, err := ResolvePublicationBindings(publication, lookup)
	if err != nil {
		t.Fatalf("ResolvePublicationBindings() error = %v", err)
	}
	if len(bindings) != 1 {
		t.Fatalf("ResolvePublicationBindings() = %d bindings, want 1", len(bindings))
	}
	binding := bindings[0]
	if binding.ExposedName != "export_excel" || binding.SourceServerID != "excel" || binding.SourceToolName != "render" {
		t.Fatalf("binding = %+v, want the draft identity", binding)
	}
	if binding.Title != "Export Excel" || binding.Description != "Export the report" {
		t.Fatalf("binding overrides = %q/%q, want the draft overrides", binding.Title, binding.Description)
	}

	descriptor, ok := binding.Descriptor.(map[string]any)
	if !ok {
		t.Fatalf("Descriptor = %T, want a JSON object", binding.Descriptor)
	}
	if descriptor["name"] != "export_excel" {
		t.Fatalf("descriptor name = %v, want the exposed name", descriptor["name"])
	}
	if descriptor["title"] != "Export Excel" || descriptor["description"] != "Export the report" {
		t.Fatalf("descriptor overrides = %v/%v, want the draft overrides", descriptor["title"], descriptor["description"])
	}
	if _, ok := descriptor["inputSchema"]; !ok {
		t.Fatalf("descriptor = %+v, want the source inputSchema", descriptor)
	}

	// The hash covers the untouched SOURCE descriptor, which is what the
	// Gateway compares against the downstream tool (gateway.ts).
	sum := sha256.Sum256([]byte(contracts.CanonicalJSON(sourceTool)))
	want := hex.EncodeToString(sum[:])
	if binding.DescriptorSHA256 != want {
		t.Fatalf("DescriptorSHA256 = %q, want %q", binding.DescriptorSHA256, want)
	}

	// Stable across repeated resolutions and independent of the presentation
	// overrides.
	overridden := publication
	overridden.Draft = append([]contracts.ToolPublicationDraftBinding(nil), publication.Draft...)
	overridden.Draft[0].Title = "Different title"
	overridden.Draft[0].Description = ""
	again, err := ResolvePublicationBindings(overridden, lookup)
	if err != nil {
		t.Fatalf("ResolvePublicationBindings() second call error = %v", err)
	}
	if again[0].DescriptorSHA256 != binding.DescriptorSHA256 {
		t.Fatalf("DescriptorSHA256 changed with presentation overrides: %q vs %q",
			again[0].DescriptorSHA256, binding.DescriptorSHA256)
	}

	if _, err := ResolvePublicationBindings(contracts.ToolPublication{ID: "empty"}, lookup); err == nil {
		t.Fatal("ResolvePublicationBindings() with an empty draft error = nil, want an error")
	} else if !strings.Contains(err.Error(), "A publication must select at least one tool") {
		t.Fatalf("empty draft error = %q, want the exact TS message", err)
	}
}

// 3. An unknown source server or tool is rejected with an error.
func TestResolvePublicationBindingsRejectsUnknownSource(t *testing.T) {
	lookup := fixtureLookup(connectedSnapshot("excel", mcpclient.Tool{Name: "render"}))
	unknownServer := contracts.ToolPublication{ID: "p", Draft: []contracts.ToolPublicationDraftBinding{{
		ExposedName: "export_excel", SourceServerID: "ghost", SourceToolName: "render",
	}}}
	if _, err := ResolvePublicationBindings(unknownServer, lookup); err == nil {
		t.Fatal("unknown server error = nil, want an error")
	} else if !strings.Contains(err.Error(), "Source MCP server is not connected: ghost") {
		t.Fatalf("unknown server error = %q, want the exact TS message", err)
	}

	unknownTool := contracts.ToolPublication{ID: "p", Draft: []contracts.ToolPublicationDraftBinding{{
		ExposedName: "export_excel", SourceServerID: "excel", SourceToolName: "missing",
	}}}
	if _, err := ResolvePublicationBindings(unknownTool, lookup); err == nil {
		t.Fatal("unknown tool error = nil, want an error")
	} else if !strings.Contains(err.Error(), "Unknown source tool: excel/missing") {
		t.Fatalf("unknown tool error = %q, want the exact TS message", err)
	}

	disconnected := fixtureLookup(ServerSnapshot{ID: "excel", Status: ServerError, Error: "boom"})
	if _, err := ResolvePublicationBindings(unknownServer, disconnected); err == nil {
		t.Fatal("disconnected server error = nil, want an error")
	}
}

// 4. Two draft entries with the same exposed name are rejected.
func TestToolPublicationsRejectsDuplicateAndReservedNames(t *testing.T) {
	publications := newTestPublications(t)
	ctx := context.Background()

	_, err := publications.Create(ctx, PublicationInput{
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

	_, err = publications.Create(ctx, PublicationInput{
		ID: "reserved", DisplayName: "Reserved", Enabled: true,
		Draft: []contracts.ToolPublicationDraftBinding{
			{ExposedName: PlatformCurrentUserToolName, SourceServerID: "a", SourceToolName: "one"},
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

// 5. Activate twice produces revisions 1 then 2, with the first preserved as
// PreviousRevision.
func TestToolPublicationsActivateKeepsImmutableRevisions(t *testing.T) {
	publications := newTestPublications(t)
	ctx := context.Background()
	if _, err := publications.Create(ctx, PublicationInput{
		ID: "report-tools", DisplayName: "Report tools", Enabled: true,
		Draft: []contracts.ToolPublicationDraftBinding{{
			ExposedName: "export_excel", SourceServerID: "excel", SourceToolName: "render",
		}},
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	first, err := publications.Activate(ctx, "report-tools", []contracts.ToolPublicationBinding{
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

	second, err := publications.Activate(ctx, "report-tools", []contracts.ToolPublicationBinding{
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
	third, err := publications.Activate(ctx, "report-tools", tools)
	if err != nil {
		t.Fatalf("third Activate() error = %v", err)
	}
	tools[0].SourceToolName = "mutated"
	if third.ActiveRevision.Tools[0].SourceToolName != "third" {
		t.Fatalf("stored revision = %+v, want an immutable copy", third.ActiveRevision.Tools)
	}

	if _, err := publications.Activate(ctx, "report-tools", nil); err == nil {
		t.Fatal("Activate() with no tools error = nil, want an error")
	} else if !strings.Contains(err.Error(), "A publication must contain at least one tool") {
		t.Fatalf("empty activate error = %q, want the exact TS message", err)
	}
	if _, err := publications.Activate(ctx, "ghost", []contracts.ToolPublicationBinding{bindingFor("x", "a", "b")}); err == nil {
		t.Fatal("Activate() unknown publication error = nil, want an error")
	} else if !strings.Contains(err.Error(), "Unknown tool publication: ghost") {
		t.Fatalf("unknown publication error = %q, want the exact TS message", err)
	}
}

// 6. ActiveRoutes omits a disabled publication.
func TestToolPublicationsActiveRoutesSkipsDisabled(t *testing.T) {
	publications := newTestPublications(t)
	ctx := context.Background()

	if _, err := publications.Create(ctx, PublicationInput{
		ID: "enabled-tools", DisplayName: "Enabled tools", Enabled: true,
		Draft: []contracts.ToolPublicationDraftBinding{{ExposedName: "one", SourceServerID: "a", SourceToolName: "one"}},
	}); err != nil {
		t.Fatalf("Create(enabled) error = %v", err)
	}
	if _, err := publications.Create(ctx, PublicationInput{
		ID: "disabled-tools", DisplayName: "Disabled tools", Enabled: false,
		Draft: []contracts.ToolPublicationDraftBinding{{ExposedName: "two", SourceServerID: "b", SourceToolName: "two"}},
	}); err != nil {
		t.Fatalf("Create(disabled) error = %v", err)
	}
	// No revision yet: omitted even though the publication is enabled.
	if _, err := publications.Create(ctx, PublicationInput{
		ID: "unpublished", DisplayName: "Unpublished", Enabled: true,
		Draft: []contracts.ToolPublicationDraftBinding{{ExposedName: "three", SourceServerID: "c", SourceToolName: "three"}},
	}); err != nil {
		t.Fatalf("Create(unpublished) error = %v", err)
	}

	if _, err := publications.Activate(ctx, "enabled-tools", []contracts.ToolPublicationBinding{bindingFor("one", "a", "one")}); err != nil {
		t.Fatalf("Activate(enabled) error = %v", err)
	}
	if _, err := publications.Activate(ctx, "disabled-tools", []contracts.ToolPublicationBinding{bindingFor("two", "b", "two")}); err != nil {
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
	if _, err := publications.Update(ctx, "enabled-tools", PublicationInput{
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

// 7. Delete removes the publication.
func TestToolPublicationsDelete(t *testing.T) {
	publications := newTestPublications(t)
	ctx := context.Background()
	if _, err := publications.Create(ctx, PublicationInput{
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

// --- service catalog ---

// The Console expects arrays, never null, for the collection fields.
func TestDocumentsMarshalEmptyCollectionsAsArrays(t *testing.T) {
	ctx := context.Background()

	publications := newTestPublications(t)
	created, err := publications.Create(ctx, PublicationInput{ID: "empty-draft", DisplayName: "Empty", Enabled: true})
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

	catalog := newTestServiceCatalog(t)
	if err := catalog.Reconcile(ctx, []CatalogCandidate{{
		ID: "svc", DisplayName: "Svc", DesiredState: contracts.DesiredCataloged,
	}}); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	entry := catalog.Get("svc")
	if entry == nil {
		t.Fatal("Get() = nil, want the reconciled entry")
	}
	raw, err = json.Marshal(entry)
	if err != nil {
		t.Fatalf("Marshal(entry) error = %v", err)
	}
	if !strings.Contains(string(raw), `"origins":[]`) || !strings.Contains(string(raw), `"conflicts":[]`) {
		t.Fatalf("entry JSON = %s, want empty origins and conflicts arrays", raw)
	}
}

func TestServiceCatalogReconcilePreservesIdentityAndConflicts(t *testing.T) {
	catalog := newTestServiceCatalog(t)
	ctx := context.Background()

	capabilities := &contracts.McpCapabilitySnapshot{CapturedAt: "2026-01-01T00:00:00Z", Tools: []any{}}
	if err := catalog.Reconcile(ctx, []CatalogCandidate{{
		ID:            "api",
		DisplayName:   "API",
		Origins:       []contracts.McpServiceOrigin{{Type: "external", Transport: "http", Target: "http://api/mcp"}},
		DesiredState:  contracts.DesiredEnabled,
		ObservedState: contracts.ObservedConnected,
		Capabilities:  capabilities,
	}}); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	first := catalog.Get("api")
	if first == nil {
		t.Fatal("Get() = nil, want the reconciled entry")
	}
	if first.UID == "" {
		t.Fatal("UID = empty, want a generated UUID")
	}
	if first.DesiredState != contracts.DesiredEnabled || first.ObservedState != contracts.ObservedConnected {
		t.Fatalf("entry states = %s/%s, want enabled/connected", first.DesiredState, first.ObservedState)
	}
	if first.LastConnectedAt == "" {
		t.Fatal("LastConnectedAt = empty, want the connect timestamp")
	}
	if first.Capabilities == nil {
		t.Fatal("Capabilities = nil, want the captured snapshot")
	}
	if len(first.Conflicts) != 0 {
		t.Fatalf("Conflicts = %+v, want none for a single source", first.Conflicts)
	}

	// A second reconcile without a fresh snapshot keeps firstSeenAt, the uid and
	// the last successful capability snapshot (grace), and updates lastSeenAt.
	if err := catalog.Reconcile(ctx, []CatalogCandidate{{
		ID:            "api",
		DisplayName:   "API",
		Origins:       []contracts.McpServiceOrigin{{Type: "external", Transport: "http", Target: "http://api/mcp"}},
		DesiredState:  contracts.DesiredEnabled,
		ObservedState: contracts.ObservedDegraded,
	}}); err != nil {
		t.Fatalf("second Reconcile() error = %v", err)
	}
	second := catalog.Get("api")
	if second.UID != first.UID || second.FirstSeenAt != first.FirstSeenAt {
		t.Fatalf("identity changed: uid %q -> %q, firstSeenAt %q -> %q", first.UID, second.UID, first.FirstSeenAt, second.FirstSeenAt)
	}
	if second.LastSeenAt == "" || second.UpdatedAt == "" {
		t.Fatal("LastSeenAt/UpdatedAt = empty, want refreshed timestamps")
	}
	if second.Capabilities == nil || second.Capabilities.CapturedAt != capabilities.CapturedAt {
		t.Fatalf("Capabilities = %+v, want the preserved snapshot", second.Capabilities)
	}
	if second.LastConnectedAt != first.LastConnectedAt {
		t.Fatalf("LastConnectedAt = %q, want the preserved %q", second.LastConnectedAt, first.LastConnectedAt)
	}

	// Two distinct owners on one id produce the TS conflict message.
	if err := catalog.Reconcile(ctx, []CatalogCandidate{
		{
			ID: "shared", DisplayName: "Shared",
			Origins:      []contracts.McpServiceOrigin{{Type: "repository", RepoID: "repo", McpID: "mcp"}},
			DesiredState: contracts.DesiredCataloged,
		},
		{
			ID: "shared", DisplayName: "Shared",
			Origins:      []contracts.McpServiceOrigin{{Type: "external", Transport: "http", Target: "http://shared/mcp"}},
			DesiredState: contracts.DesiredCataloged,
		},
	}); err != nil {
		t.Fatalf("conflicting Reconcile() error = %v", err)
	}
	conflicted := catalog.Get("shared")
	if conflicted == nil || len(conflicted.Conflicts) != 1 {
		t.Fatalf("Conflicts = %+v, want one conflict", conflicted)
	}
	if want := "服务 ID shared 同时由 2 个来源占用"; conflicted.Conflicts[0] != want {
		t.Fatalf("Conflicts[0] = %q, want %q", conflicted.Conflicts[0], want)
	}
	if len(conflicted.Origins) != 2 {
		t.Fatalf("Origins = %+v, want both origins", conflicted.Origins)
	}

	// A repository origin and the deployment origin of the same MCP are one
	// owner, so no conflict is reported.
	if err := catalog.Reconcile(ctx, []CatalogCandidate{
		{
			ID: "managed", DisplayName: "Managed",
			Origins:      []contracts.McpServiceOrigin{{Type: "repository", RepoID: "repo", McpID: "mcp"}},
			DesiredState: contracts.DesiredCataloged,
		},
		{
			ID: "managed", DisplayName: "Managed",
			Origins:      []contracts.McpServiceOrigin{{Type: "deployment", RepoID: "repo", McpID: "mcp", DeploymentID: "d1"}},
			DesiredState: contracts.DesiredEnabled,
		},
	}); err != nil {
		t.Fatalf("managed Reconcile() error = %v", err)
	}
	managed := catalog.Get("managed")
	if managed == nil || len(managed.Conflicts) != 0 {
		t.Fatalf("managed Conflicts = %+v, want none", managed)
	}
	if managed.DesiredState != contracts.DesiredEnabled {
		t.Fatalf("managed DesiredState = %s, want enabled", managed.DesiredState)
	}
	if len(managed.Origins) != 2 {
		t.Fatalf("managed Origins = %+v, want both origins", managed.Origins)
	}

	// Entries whose sources disappeared are dropped, like the TS projection.
	if err := catalog.Reconcile(ctx, []CatalogCandidate{}); err != nil {
		t.Fatalf("empty Reconcile() error = %v", err)
	}
	if list := catalog.List(); len(list) != 0 {
		t.Fatalf("List() = %+v, want the projection rebuilt from the candidates", list)
	}
}

func TestServiceCatalogDesiredStateAndRemove(t *testing.T) {
	catalog := newTestServiceCatalog(t)
	ctx := context.Background()

	cataloged := []CatalogCandidate{{
		ID: "repo-service", DisplayName: "Repo service",
		Origins:      []contracts.McpServiceOrigin{{Type: "repository", RepoID: "repo", McpID: "mcp"}},
		DesiredState: contracts.DesiredCataloged,
	}}
	if err := catalog.Reconcile(ctx, cataloged); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	if entry := catalog.Get("repo-service"); entry.DesiredState != contracts.DesiredCataloged {
		t.Fatalf("DesiredState = %s, want cataloged", entry.DesiredState)
	}

	// A state a source claimed earlier survives a reconcile whose sources claim
	// nothing: the entry keeps what it had instead of falling back to cataloged.
	enabled := []CatalogCandidate{{
		ID: "repo-service", DisplayName: "Repo service",
		Origins:      []contracts.McpServiceOrigin{{Type: "external", Transport: "http", Target: "http://repo/mcp"}},
		DesiredState: contracts.DesiredEnabled,
	}}
	if err := catalog.Reconcile(ctx, enabled); err != nil {
		t.Fatalf("second Reconcile() error = %v", err)
	}
	if entry := catalog.Get("repo-service"); entry.DesiredState != contracts.DesiredEnabled {
		t.Fatalf("DesiredState = %s, want enabled", entry.DesiredState)
	}
	unclaimed := []CatalogCandidate{{
		ID: "repo-service", DisplayName: "Repo service",
		Origins: []contracts.McpServiceOrigin{{Type: "external", Transport: "http", Target: "http://repo/mcp"}},
	}}
	if err := catalog.Reconcile(ctx, unclaimed); err != nil {
		t.Fatalf("third Reconcile() error = %v", err)
	}
	if entry := catalog.Get("repo-service"); entry.DesiredState != contracts.DesiredEnabled {
		t.Fatalf("DesiredState = %s, want the state kept from the previous reconcile", entry.DesiredState)
	}

	// A source that claims a state wins over the kept one.
	disabled := []CatalogCandidate{{
		ID: "repo-service", DisplayName: "Repo service",
		Origins:      []contracts.McpServiceOrigin{{Type: "external", Transport: "http", Target: "http://repo/mcp"}},
		DesiredState: contracts.DesiredDisabled,
	}}
	if err := catalog.Reconcile(ctx, disabled); err != nil {
		t.Fatalf("fourth Reconcile() error = %v", err)
	}
	if entry := catalog.Get("repo-service"); entry.DesiredState != contracts.DesiredDisabled {
		t.Fatalf("DesiredState = %s, want the source state disabled", entry.DesiredState)
	}

	if err := catalog.Remove(ctx, "repo-service"); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if entry := catalog.Get("repo-service"); entry != nil {
		t.Fatalf("Get() after Remove() = %+v, want nil", entry)
	}
	if err := catalog.Remove(ctx, "repo-service"); err != nil {
		t.Fatalf("Remove() of a missing entry error = %v, want nil", err)
	}
}

// TestToolPublicationsReturnedRevisionsShareNothingWithTheStore pins the copy
// depth of a returned publication.
//
// cloneRevision used to copy the tools slice only, so every `Descriptor any` map
// stayed shared with the stored document: a caller editing a descriptor in place
// changed control-plane state without persisting it (and without any write to
// race). cloneBindings in the same file was already a deep copy.
func TestToolPublicationsReturnedRevisionsShareNothingWithTheStore(t *testing.T) {
	publications := newTestPublications(t)
	ctx := context.Background()
	if _, err := publications.Create(ctx, PublicationInput{
		ID: "report-tools", DisplayName: "Report tools", Enabled: true,
		Draft: []contracts.ToolPublicationDraftBinding{{
			ExposedName: "export_excel", SourceServerID: "excel", SourceToolName: "render",
		}},
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := publications.Activate(ctx, "report-tools", []contracts.ToolPublicationBinding{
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
