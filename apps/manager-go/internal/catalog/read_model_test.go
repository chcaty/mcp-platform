package catalog

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestCatalogReadersApplyCurrentConfiguration(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*contracts.RepositorySpec)
		want   int
	}{
		{"unchanged", func(*contracts.RepositorySpec) {}, 2},
		{"disabled", func(s *contracts.RepositorySpec) { s.Enabled = false }, 0},
		{"selected", func(s *contracts.RepositorySpec) {
			s.MCPSelection = &contracts.MCPSelection{MCPIDs: []string{"orders"}}
		}, 1},
		{"changed remote", func(s *contracts.RepositorySpec) { s.URL = "https://example.com/other.git" }, 0},
		{"changed ref", func(s *contracts.RepositorySpec) { s.Ref = "release" }, 0},
		{"changed display name", func(s *contracts.RepositorySpec) { s.DisplayName = "New name" }, 2},
		{"invalid persisted selection", func(s *contracts.RepositorySpec) { s.MCPSelection = &contracts.MCPSelection{} }, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, store := seededSyncService(t, nil)
			ctx := context.Background()
			_, err := store.Mutate(ctx, func(d *CatalogDocument) error {
				spec := d.Repositories["repo"]
				d.Checkouts["repo"] = CatalogEntry{Spec: spec,
					Checkout: &contracts.RepositoryCheckout{Commit: "previous-commit", Directory: "/internal/checkout"},
					Mcps:     map[string]contracts.CatalogMcp{"orders": {ID: "orders", Subdir: "orders"}, "weather": {ID: "weather", Subdir: "weather"}},
				}
				test.change(&spec)
				d.Repositories["repo"] = spec
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			entry, err := service.Entry(ctx, "repo")
			if err != nil || entry == nil {
				t.Fatalf("entry = %v, %v", entry, err)
			}
			if len(entry.Mcps) != test.want {
				t.Fatalf("MCP count = %d, want %d", len(entry.Mcps), test.want)
			}
			if !reflect.DeepEqual(entry.Spec, store.Get().Repositories["repo"]) {
				t.Fatal("entry contains stale configuration")
			}
			entries, err := service.Entries(ctx)
			if err != nil || len(entries) != 1 || len(entries[0].Mcps) != test.want {
				t.Fatalf("entries = %v, %v", entries, err)
			}
			views, err := service.List(ctx)
			if err != nil || len(views) != 1 || views[0].Checkout == nil {
				t.Fatalf("views = %v, %v", views, err)
			}
			view, err := service.Get(ctx, "repo")
			if err != nil || view == nil || len(view.Checkout.Mcps) != test.want {
				t.Fatalf("view = %v, %v", view, err)
			}
			if len(views[0].Checkout.Mcps) != test.want {
				t.Fatal("List bypassed current selection")
			}
			if view.Checkout.Directory != "" {
				t.Fatal("public view exposed checkout directory")
			}
			if view.Checkout.Ref != "main" {
				t.Fatal("historical checkout was relabeled with the current ref")
			}
			mcp, err := service.FindMcp(ctx, "repo", "weather")
			if err != nil {
				t.Fatal(err)
			}
			if (mcp != nil) != (test.want == 2) {
				t.Fatalf("weather lookup = %v", mcp)
			}
			if len(store.Get().Checkouts["repo"].Mcps) != 2 {
				t.Fatal("read projection changed persisted history")
			}
		})
	}
}

func TestCanceledSelectionUpdateHidesUnselectedHistory(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	git := newFakeGit()
	git.onFetch = cancel
	service, store := seededSyncService(t, git)
	if _, err := store.Mutate(context.Background(), func(d *CatalogDocument) error {
		entry := d.Checkouts["repo"]
		entry.Mcps = map[string]contracts.CatalogMcp{"orders": {ID: "orders", Subdir: "orders"}, "weather": {ID: "weather", Subdir: "weather"}}
		d.Checkouts["repo"] = entry
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	spec := store.Get().Repositories["repo"]
	spec.MCPSelection = &contracts.MCPSelection{MCPIDs: []string{"orders"}}
	if _, err := service.Put(ctx, spec); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
	entry, err := service.Entry(context.Background(), "repo")
	if err != nil || entry == nil || len(entry.Mcps) != 1 {
		t.Fatalf("entry = %v, %v", entry, err)
	}
	if _, ok := entry.Mcps["weather"]; ok {
		t.Fatal("unselected MCP remained visible")
	}
}

func TestEntryIgnoresOrphanedCheckout(t *testing.T) {
	service, store := seededSyncService(t, nil)
	ctx := context.Background()
	if _, err := store.Mutate(ctx, func(d *CatalogDocument) error { delete(d.Repositories, "repo"); return nil }); err != nil {
		t.Fatal(err)
	}
	entry, err := service.Entry(ctx, "repo")
	if err != nil || entry != nil {
		t.Fatalf("orphaned entry = %v, %v", entry, err)
	}
}

func TestProjectEntryOwnsNestedValues(t *testing.T) {
	spec := contracts.RepositorySpec{ID: "repo", URL: "remote", Ref: "main", Enabled: true, MCPSelection: &contracts.MCPSelection{MCPIDs: []string{"orders"}}}
	document := NewCatalogDocument()
	document.Repositories[spec.ID] = spec
	document.Checkouts[spec.ID] = CatalogEntry{Spec: spec, Checkout: &contracts.RepositoryCheckout{Issues: []contracts.RepositoryScanIssue{{Message: "original"}}}, Mcps: map[string]contracts.CatalogMcp{
		"orders": {ID: "orders", Subdir: "orders", Build: contracts.McpBuildSpec{BuildArgs: map[string]string{"key": "original"}},
			ImageTags: []string{"original"}, Endpoints: []contracts.McpEndpoint{{Path: "original"}},
			Development: &contracts.McpDevelopmentSpec{StartCommand: []string{"original"}, Env: map[string]string{"key": "original"}},
			Runtime:     contracts.McpRuntimeSpec{Env: map[string]string{"key": "original"}, Docker: &contracts.McpDockerRuntime{Labels: map[string]string{"key": "original"}, Resources: &contracts.McpDockerResources{Memory: "original"}}, Autoscaling: &contracts.McpAutoscalingSpec{MinReplicas: 1}},
		},
	}}
	before := contracts.CanonicalJSON(document)
	entry := projectEntry(document, spec)
	entry.Spec.MCPSelection.MCPIDs[0] = "changed"
	entry.Checkout.Issues[0].Message = "changed"
	mcp := entry.Mcps["orders"]
	mcp.Build.BuildArgs["key"] = "changed"
	mcp.ImageTags[0] = "changed"
	mcp.Endpoints[0].Path = "changed"
	mcp.Development.StartCommand[0] = "changed"
	mcp.Development.Env["key"] = "changed"
	mcp.Runtime.Env["key"] = "changed"
	mcp.Runtime.Docker.Labels["key"] = "changed"
	mcp.Runtime.Docker.Resources.Memory = "changed"
	mcp.Runtime.Autoscaling.MinReplicas = 9
	delete(entry.Mcps, "orders")
	if before != contracts.CanonicalJSON(document) {
		t.Fatal("reader mutated persisted state through aliases")
	}
}
