package adminapi

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/authorization"
	"github.com/mcp-platform/manager/internal/control"
	"github.com/mcp-platform/manager/internal/deploy"
	"github.com/mcp-platform/manager/internal/servicecatalog"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
	"github.com/mcp-platform/manager/internal/testfixture"
)

func TestManagementSharedEndpointScope(t *testing.T) {
	f := newAPIFixture(t, false)
	a := testfixture.Deployment()
	a.ID, a.McpID, a.InternalURL = "a", "first", "http://demo.internal"
	a.Endpoints = []contracts.McpEndpoint{{ID: "demo", Path: "/mcp"}, {ID: "first-other", Path: "/other"}}
	b := a
	b.ID, b.McpID, b.InternalURL = "b", "second", "http://elsewhere.internal"
	path := filepath.Join(f.dir, "overlap.json")
	testfixture.WriteDocument(t, path, deploy.Document{Version: 1, Deployments: map[string]contracts.Deployment{"a": a, "b": b}})
	f.configure(func(options *control.Options) {
		options.Deployments = deploy.New(deploy.Options{Store: docstore.NewFile(path, deploy.DefaultDocument, deploy.NormalizeDocument)})
	})
	for _, tc := range []struct {
		name string
		ids  []string
		want bool
	}{
		{"first deployment only", []string{"first"}, false},
		{"second deployment only", []string{"second"}, false},
		{"endpoint alias only", []string{"demo"}, false},
		{"both MCPs", []string{"first", "second"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grant := managementTestGrant(tc.ids, authorization.PermissionPublish)
			value, err := f.api.Execute(t.Context(), "list_mcps", nil, grant)
			if err != nil {
				t.Fatal(err)
			}
			visible := false
			for _, item := range value.([]any) {
				if item.(map[string]any)["id"] == "demo" {
					visible = true
				}
			}
			if visible != tc.want {
				t.Errorf("listed shared endpoint = %t, want %t", visible, tc.want)
			}
			_, err = f.api.Execute(t.Context(), "publish_tools", json.RawMessage(`{"publicationId":"pub-1"}`), grant)
			if (err == nil) != tc.want {
				t.Errorf("publish shared endpoint error = %v, want allowed %t", err, tc.want)
			}
		})
	}
}

func TestManagementServerScopeRequiresCurrentEvidence(t *testing.T) {
	f := newAPIFixture(t, true)
	path := filepath.Join(f.dir, "offline-external.json")
	testfixture.WriteDocument(t, path, contracts.PlatformConfig{MCPServers: map[string]contracts.McpServerConfig{
		"offline-external": {Transport: "http", URL: "http://offline.internal/mcp"},
	}})
	useFileConfig(t, f, path)
	if err := f.registry.Remove(t.Context(), "local-1"); err != nil {
		t.Fatal(err)
	}
	err := f.plane.ServiceCatalog().Reconcile(t.Context(), []servicecatalog.Candidate{
		{ID: "forgotten", Origins: []contracts.McpServiceOrigin{{Type: "local"}}},
		{ID: "demo", Origins: []contracts.McpServiceOrigin{{Type: "repository", McpID: "another-mcp"}}},
		{ID: "dep-1", Origins: []contracts.McpServiceOrigin{{Type: "external"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	grant := managementTestGrant([]string{"local-1", "offline-external", "forgotten", "demo", "unseen", "svc-1"}, authorization.PermissionPublish)
	scope, err := f.api.serverScope(t.Context(), grant, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id   string
		want bool
	}{
		{"local-1", true}, {"offline-external", true}, {"forgotten", false},
		{"demo", false}, {"unseen", false}, {"dep-1", false},
	} {
		if got := scope.allows(tc.id); got != tc.want {
			t.Errorf("scope[%s] = %t, want %t", tc.id, got, tc.want)
		}
	}
}

func TestManagementPublicationUsesAuthorizedSnapshot(t *testing.T) {
	f := newAPIFixture(t, false)
	publication := *f.publications.Get("pub-1")
	lookup, err := f.api.authorizeManagementPublication(t.Context(), managementTestGrant([]string{"demo"}, authorization.PermissionPublish), publication)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.registry.Reload(t.Context(), "demo", contracts.McpServerConfig{
		Transport: "http", URL: "http://replacement.internal/mcp", Enabled: false,
	}); err != nil {
		t.Fatal(err)
	}
	source, ok := lookup("demo")
	if !ok || !source.Connected || len(source.Tools) == 0 {
		t.Fatal("publication did not retain the authorized source's tools")
	}
	if _, ok := lookup("offdemo"); ok {
		t.Fatal("snapshot lookup reached a source outside the draft")
	}
}

func TestManagementMultiEndpointParentDoesNotOwnAnotherLiveRoute(t *testing.T) {
	f := newAPIFixture(t, false)
	d := testfixture.Deployment()
	d.ID, d.McpID, d.InternalURL = "demo", "suite", "http://suite.internal"
	d.Endpoints = []contracts.McpEndpoint{{ID: "offdemo", Path: "/one"}, {ID: "offline", Path: "/two"}}
	path := filepath.Join(f.dir, "multi.json")
	testfixture.WriteDocument(t, path, deploy.Document{Version: 1, Deployments: map[string]contracts.Deployment{d.ID: d}})
	f.configure(func(options *control.Options) {
		options.Deployments = deploy.New(deploy.Options{Store: docstore.NewFile(path, deploy.DefaultDocument, deploy.NormalizeDocument)})
	})
	scope, err := f.api.serverScope(t.Context(), managementTestGrant([]string{"suite"}), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if scope.allows("demo") || scope.allows("offdemo") || !scope.allows("offline") {
		t.Fatalf("parent or mismatched live target was treated as a suite endpoint: %v", scope)
	}
}
