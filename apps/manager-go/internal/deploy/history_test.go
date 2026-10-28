package deploy

import (
	"context"
	"errors"
	"testing"

	"github.com/mcp-platform/contracts"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

func TestDeploymentHistoryFiltersAndCopiesNestedState(t *testing.T) {
	store := docstore.NewFile("", func() Document {
		return Document{Deployments: map[string]contracts.Deployment{
			"a": {ID: "a", RepoID: "repo", McpID: "allowed", UpdatedAt: "2026", Pods: []contracts.DeploymentPod{{URL: "10.0.0.1"}}},
			"b": {ID: "b", RepoID: "repo", McpID: "allowed", UpdatedAt: "2026"},
			"c": {ID: "c", RepoID: "repo", McpID: "denied", UpdatedAt: "2027"},
			"d": {ID: "d", RepoID: "other", McpID: "allowed", UpdatedAt: "2027"},
		}}
	}, nil)
	m := &Manager{store: store}
	ctx := context.Background()
	page, err := m.ListPage(ctx, "repo", "", 1, 0, func(id string) bool { return id == "allowed" })
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 1 || page[0].ID != "a" {
		t.Fatalf("page=%+v", page)
	}
	page[0].Pods[0].URL = "changed"
	selected, err := m.Get(ctx, "a")
	if err != nil || selected == nil {
		t.Fatalf("selected=%+v %v", selected, err)
	}
	if selected.Pods[0].URL != "10.0.0.1" {
		t.Fatal("page aliases nested state")
	}
	selected.Pods[0].URL = "changed-again"
	again, err := m.Get(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	if again.Pods[0].URL != "10.0.0.1" {
		t.Fatal("Get aliases nested state")
	}
	second, err := m.ListPage(ctx, "repo", "", 1, 1, func(id string) bool { return id == "allowed" })
	if err != nil || len(second) != 1 || second[0].ID != "b" {
		t.Fatalf("second=%+v %v", second, err)
	}
}

func TestDeploymentHistoryStopsAuthorizationAfterCancellation(t *testing.T) {
	for _, current := range []bool{false, true} {
		t.Run(map[bool]string{false: "page", true: "current"}[current], func(t *testing.T) {
			store := docstore.NewFile("", func() Document {
				return Document{Deployments: map[string]contracts.Deployment{
					"one":   {ID: "one", RepoID: "repo", McpID: "weather"},
					"two":   {ID: "two", RepoID: "repo", McpID: "weather"},
					"three": {ID: "three", RepoID: "repo", McpID: "weather"},
				}}
			}, nil)
			m := &Manager{store: store}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			visited := 0
			allow := func(string) bool { visited++; cancel(); return true }
			var page []contracts.Deployment
			var err error
			if current {
				page, err = m.CurrentForService(ctx, "repo", "weather", allow)
			} else {
				page, err = m.ListPage(ctx, "repo", "weather", 1, 0, allow)
			}
			if !errors.Is(err, context.Canceled) || page != nil || visited != 1 {
				t.Fatalf("canceled query=%+v err=%v visited=%d", page, err, visited)
			}
		})
	}
}

func TestDeploymentHistoryTargetsOlderCustomIDBeforePagination(t *testing.T) {
	store := docstore.NewFile("", func() Document {
		return Document{Deployments: map[string]contracts.Deployment{
			"custom-service":      {ID: "custom-service", RepoID: "repo", McpID: "weather", UpdatedAt: "2020", Image: "original-image", Pods: []contracts.DeploymentPod{{URL: "original-url"}}},
			"newer-other-service": {ID: "newer-other-service", RepoID: "repo", McpID: "other", UpdatedAt: "2030"},
		}}
	}, nil)
	m := &Manager{store: store}
	page, err := m.ListPage(context.Background(), "repo", "weather", 1, 0, func(id string) bool { return id == "weather" })
	if err != nil || len(page) != 1 || page[0].ID != "custom-service" || page[0].Image != "original-image" || page[0].Pods[0].URL != "original-url" {
		t.Fatalf("targeted page=%+v %v", page, err)
	}
	denied, err := m.ListPage(context.Background(), "repo", "weather", 1, 0, func(string) bool { return false })
	if err != nil || len(denied) != 0 {
		t.Fatalf("target filter bypassed authorization: %+v %v", denied, err)
	}
}

func TestCurrentForServicePrefersNonStoppedThenNewestAny(t *testing.T) {
	ctx := context.Background()
	store := docstore.NewFile("", func() Document {
		return Document{Deployments: map[string]contracts.Deployment{
			"custom-active": {ID: "custom-active", RepoID: "repo", McpID: "weather", UpdatedAt: "2020", State: contracts.DeploymentHealthy, Image: "active-image", Pods: []contracts.DeploymentPod{{URL: "active-url"}}},
			"older-active":  {ID: "older-active", RepoID: "repo", McpID: "weather", UpdatedAt: "2019", State: contracts.DeploymentError},
			"newer-stopped": {ID: "newer-stopped", RepoID: "repo", McpID: "weather", UpdatedAt: "2030", State: contracts.DeploymentStopped, Image: "stopped-image"},
			"other-repo":    {ID: "other-repo", RepoID: "other", McpID: "weather", UpdatedAt: "2040", State: contracts.DeploymentHealthy},
			"other-service": {ID: "other-service", RepoID: "repo", McpID: "other", UpdatedAt: "2040", State: contracts.DeploymentHealthy},
		}}
	}, nil)
	m := &Manager{store: store}
	current, err := m.CurrentForService(ctx, "repo", "weather", func(id string) bool { return id == "weather" })
	if err != nil || len(current) != 1 || current[0].ID != "custom-active" || current[0].Image != "active-image" {
		t.Fatalf("current=%+v %v", current, err)
	}
	current[0].Pods[0].URL = "modified"
	original, err := m.Get(ctx, "custom-active")
	if err != nil || original.Pods[0].URL != "active-url" {
		t.Fatalf("prefill alias: %+v %v", original, err)
	}
	denied, err := m.CurrentForService(ctx, "repo", "weather", func(string) bool { return false })
	if err != nil || denied == nil || len(denied) != 0 {
		t.Fatalf("denied=%+v %v", denied, err)
	}
	missing, err := m.CurrentForService(ctx, "missing", "weather", nil)
	if err != nil || missing == nil || len(missing) != 0 {
		t.Fatalf("missing=%+v %v", missing, err)
	}
	if _, err := store.Mutate(ctx, func(document *Document) error {
		for id, deployment := range document.Deployments {
			deployment.State = contracts.DeploymentStopped
			document.Deployments[id] = deployment
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	fallback, err := m.CurrentForService(ctx, "repo", "weather", nil)
	if err != nil || len(fallback) != 1 || fallback[0].ID != "newer-stopped" || fallback[0].Image != "stopped-image" {
		t.Fatalf("fallback=%+v %v", fallback, err)
	}
}
