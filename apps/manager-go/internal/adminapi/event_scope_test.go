package adminapi

import (
	"context"
	"reflect"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/catalog"
	"github.com/mcp-platform/manager/internal/runtime"
)

func TestRepositoryEventsScopeAndResourceInvalidation(t *testing.T) {
	f := newEventFixture(t)
	stream := openEventReader(t, f.api, f.projectCookie, "repo", "")
	first := stream.next(t, "ready")
	if _, err := f.builds.Mutate(t.Context(), func(d *build.BuildsDocument) error {
		d.Jobs["hidden"] = contracts.BuildJob{ID: "hidden", RepoID: "repo", McpID: "private", Phase: contracts.BuildBuilding}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	stream.quiet(t)
	if _, err := f.builds.Mutate(t.Context(), func(d *build.BuildsDocument) error {
		job := d.Jobs["b"]
		job.Phase = contracts.BuildFailed
		d.Jobs["b"] = job
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	changed := stream.next(t, "changed")
	if changed.Revision == first.Revision || !reflect.DeepEqual(changed.Resources, []string{"builds", "runtime"}) {
		t.Fatalf("%+v", changed)
	}
	if _, err := f.deployments.Mutate(t.Context(), func(d *runtime.DeploymentsDocument) error {
		instance := d.Deployments["d"]
		instance.State = contracts.DeploymentUnhealthy
		d.Deployments["d"] = instance
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if next := stream.next(t, "changed"); !reflect.DeepEqual(next.Resources, []string{"deployments", "runtime"}) {
		t.Fatalf("%+v", next)
	}
	if _, err := f.builds.Mutate(t.Context(), func(*build.BuildsDocument) error { return nil }); err != nil {
		t.Fatal(err)
	}
	stream.quiet(t)
}

func TestRepositoryEventsFilterCatalogProjection(t *testing.T) {
	f := newEventFixture(t)
	stream := openEventReader(t, f.api, f.projectCookie, "repo", "")
	stream.next(t, "ready")
	if _, err := f.catalog.Mutate(t.Context(), func(d *catalog.CatalogDocument) error {
		spec := d.Repositories["hidden"]
		spec.DisplayName = "private repository change"
		d.Repositories["hidden"] = spec
		spec = d.Repositories["repo"]
		spec.SecretRef = "env:PRIVATE_KEY"
		d.Repositories["repo"] = spec
		entry := d.Checkouts["repo"]
		mcp := entry.Mcps["private"]
		mcp.DisplayName = "private MCP change"
		entry.Mcps["private"] = mcp
		d.Checkouts["repo"] = entry
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	stream.quiet(t)
	if _, err := f.catalog.Mutate(t.Context(), func(d *catalog.CatalogDocument) error {
		entry := d.Checkouts["repo"]
		mcp := entry.Mcps["visible"]
		mcp.DisplayName = "visible change"
		entry.Mcps["visible"] = mcp
		d.Checkouts["repo"] = entry
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if next := stream.next(t, "changed"); !reflect.DeepEqual(next.Resources, []string{"repositories", "runtime"}) {
		t.Fatalf("%+v", next)
	}
}

func TestRepositoryEventsReconnectAlwaysResynchronizes(t *testing.T) {
	f := newEventFixture(t)
	stream := openEventReader(t, f.api, f.projectCookie, "repo", "")
	first := stream.next(t, "ready")
	stream.close()
	if _, err := f.builds.Mutate(context.Background(), func(d *build.BuildsDocument) error {
		job := d.Jobs["b"]
		job.Error = "while disconnected"
		d.Jobs["b"] = job
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	second := openEventReader(t, f.api, f.projectCookie, "repo", first.Revision).next(t, "ready")
	if first.Revision == second.Revision || len(second.Resources) != 4 {
		t.Fatalf("reconnect skipped resync: %+v", second)
	}
}
