package servicecatalog

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

func newTestServiceCatalog(t *testing.T) *Catalog {
	t.Helper()
	store := docstore.NewFile(
		filepath.Join(t.TempDir(), "service-catalog.json"),
		CreateDefault,
		NormalizeDocument,
	)
	catalog := New(store)
	if err := catalog.Load(context.Background()); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	return catalog
}

func TestServiceCatalogMarshalsEmptyCollectionsAsArrays(t *testing.T) {
	ctx := context.Background()
	catalog := newTestServiceCatalog(t)
	if err := catalog.Reconcile(ctx, []Candidate{{
		ID: "svc", DisplayName: "Svc", DesiredState: contracts.DesiredCataloged,
	}}); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}
	entry := catalog.Get("svc")
	if entry == nil {
		t.Fatal("Get() = nil, want the reconciled entry")
	}
	raw, err := json.Marshal(entry)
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
	if err := catalog.Reconcile(ctx, []Candidate{{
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
	if err := catalog.Reconcile(ctx, []Candidate{{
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
	if err := catalog.Reconcile(ctx, []Candidate{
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
	if err := catalog.Reconcile(ctx, []Candidate{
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
	if err := catalog.Reconcile(ctx, []Candidate{}); err != nil {
		t.Fatalf("empty Reconcile() error = %v", err)
	}
	if list := catalog.List(); len(list) != 0 {
		t.Fatalf("List() = %+v, want the projection rebuilt from the candidates", list)
	}
}

func TestServiceCatalogDesiredStateAndRemove(t *testing.T) {
	catalog := newTestServiceCatalog(t)
	ctx := context.Background()

	cataloged := []Candidate{{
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
	enabled := []Candidate{{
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
	unclaimed := []Candidate{{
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
	disabled := []Candidate{{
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
