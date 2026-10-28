package servicecatalog

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

func TestServiceCatalogReconcileOnlyWritesOnChange(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "service-catalog.json")
	store := docstore.NewFile(path, CreateDefault, NormalizeDocument)
	catalog := New(store)
	if err := catalog.Load(ctx); err != nil {
		t.Fatal(err)
	}
	first := Candidate{
		ID: "first", DisplayName: "First",
		DesiredState: contracts.DesiredEnabled, ObservedState: contracts.ObservedConnected,
		Capabilities: &contracts.McpCapabilitySnapshot{CapturedAt: "2026-01-01T00:00:00Z", Tools: []any{"read"}},
	}
	if err := catalog.Reconcile(ctx, []Candidate{first}); err != nil {
		t.Fatal(err)
	}
	before := catalog.Get("first")
	if before == nil {
		t.Fatal("first service was not cataloged")
	}
	oldTime := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(path, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	// A new observation time alone must not rewrite the catalog or change the
	// timestamps shown in the Console.
	first.Capabilities.CapturedAt = "2026-02-01T00:00:00Z"
	if err := catalog.Reconcile(ctx, []Candidate{first}); err != nil {
		t.Fatal(err)
	}
	unchanged := catalog.Get("first")
	if unchanged.LastSeenAt != before.LastSeenAt || unchanged.UpdatedAt != before.UpdatedAt ||
		unchanged.LastConnectedAt != before.LastConnectedAt || unchanged.Capabilities.CapturedAt != before.Capabilities.CapturedAt {
		t.Fatalf("unchanged service timestamps changed: before=%+v after=%+v", before, unchanged)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(oldTime) {
		t.Fatalf("unchanged catalog was written: mtime=%s", info.ModTime())
	}

	second := Candidate{ID: "second", DisplayName: "Second", ObservedState: contracts.ObservedStarting}
	if err := catalog.Reconcile(ctx, []Candidate{first, second}); err != nil {
		t.Fatal(err)
	}
	if catalog.Get("second") == nil {
		t.Fatal("new service was not cataloged")
	}
	if got := catalog.Get("first"); got.UpdatedAt != before.UpdatedAt {
		t.Fatalf("adding another service changed the first service: %+v", got)
	}
	info, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.ModTime().Equal(oldTime) {
		t.Fatal("adding a service did not persist the catalog")
	}

	first.ObservedState = contracts.ObservedError
	first.Error = "connection lost"
	if err := catalog.Reconcile(ctx, []Candidate{first, second}); err != nil {
		t.Fatal(err)
	}
	changed := catalog.Get("first")
	if changed.ObservedState != contracts.ObservedError || changed.Error != "connection lost" {
		t.Fatalf("changed service state was not cataloged: %+v", changed)
	}
	if changed.LastConnectedAt != before.LastConnectedAt {
		t.Fatal("a failed service should keep its last successful connection time")
	}
}
