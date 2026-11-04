package adminapi

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/control"
	"github.com/mcp-platform/manager/internal/servicecatalog"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

func TestMarketplaceProjectsLiveServiceWithoutPublicAddressOrNewProbes(t *testing.T) {
	f := newAPIFixture(t, true)
	before := len(f.gateway.Calls())
	response := do(t, f.api, http.MethodGet, "/api/marketplace?source=local", "")
	var page contracts.MarketList
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || len(page.Items) != 1 || len(page.Items[0].Services) != 1 {
		t.Fatalf("service projection: %d %s", response.Code, response.Body.String())
	}
	service := page.Items[0].Services[0]
	if service.ID != "local-1" || service.ObservedState != contracts.ObservedConnected || !service.Capabilities.Known || service.Capabilities.PlaygroundTools != 1 {
		t.Fatalf("live service = %+v", service)
	}
	if len(f.gateway.Calls()) != before {
		t.Fatal("directory read started another probe or tool call")
	}
}

func TestMarketplaceDoesNotTreatPersistedConnectionAsLive(t *testing.T) {
	catalog := servicecatalog.New(docstore.NewFile(filepath.Join(t.TempDir(), "catalog.json"), servicecatalog.CreateDefault, servicecatalog.NormalizeDocument))
	if err := catalog.Reconcile(t.Context(), []servicecatalog.Candidate{{
		ID: "cached", ObservedState: contracts.ObservedConnected,
		Capabilities: &contracts.McpCapabilitySnapshot{Tools: []any{"stale-tool"}},
	}}); err != nil {
		t.Fatal(err)
	}
	api := New(Options{Plane: control.New(control.Options{ServiceCatalog: catalog})})
	response := do(t, api, http.MethodGet, "/api/marketplace", "")
	var page contracts.MarketList
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || len(page.Items) != 1 || len(page.Items[0].Services) != 1 {
		t.Fatalf("cached service projection: %d %s", response.Code, response.Body.String())
	}
	entry := page.Items[0]
	if entry.ObservedState == "connected" || entry.Capabilities.Known || entry.Capabilities.Tools != 0 || entry.Services[0].ObservedState == contracts.ObservedConnected {
		t.Fatalf("persisted connection offered as live: %+v", entry)
	}
}
