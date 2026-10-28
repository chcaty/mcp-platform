package control

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/gatewaycontrol"
	"github.com/mcp-platform/manager/internal/pipeline"
	"github.com/mcp-platform/manager/internal/testfixture"
)

type startupDeployments struct{}

func (startupDeployments) Deploy(context.Context, pipeline.PipelineDeployOptions) (*contracts.Deployment, error) {
	return &contracts.Deployment{ID: "d", State: contracts.DeploymentHealthy}, nil
}
func (startupDeployments) Get(context.Context, string) (*contracts.Deployment, error) {
	return nil, nil
}

func TestStartupPipelinePublishesAndAuditsAfterRecovery(t *testing.T) {
	ctx := context.Background()
	builds := build.NewManager(build.ManagerOptions{Store: database.NewFileDocStore("", func() build.BuildsDocument {
		return build.BuildsDocument{Jobs: map[string]contracts.BuildJob{"b": {ID: "b", RepoID: "r", McpID: "m", Phase: contracts.BuildDone, Tag: "built", Manifest: &contracts.CatalogMcp{ID: "m", RepoID: "r"}}}}
	}, nil)})
	pipelines := pipeline.NewManager(pipeline.Options{Store: database.NewFileDocStore("", func() pipeline.PipelinesDocument {
		return pipeline.PipelinesDocument{Pipelines: map[string]contracts.Pipeline{"p": {ID: "p", RepoID: "r", McpID: "m", BuildID: "b", Tag: "built", Phase: contracts.PipelineQueued}}}
	}, nil), Builds: builds, Deployments: startupDeployments{}})
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	plane := New(Options{Builds: builds, Pipelines: pipelines, Audit: database.NewFileAuditStore(path)})
	t.Cleanup(func() {
		if err := plane.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	if err := plane.Init(ctx); err != nil {
		t.Fatal(err)
	}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("recovered pipeline finished without its publication/audit hook")
		case <-ticker.C:
		}
	}
	events := readAuditFile(t, path)
	if len(events) != 1 || events[0].Action != "pipeline.finish" || events[0].RequestID != "p" {
		t.Fatalf("recovery audit = %+v", events)
	}
}

type blockedStartupSnapshot struct{ entered, release chan struct{} }

func (s *blockedStartupSnapshot) Load(context.Context) (*contracts.GatewaySnapshot, error) {
	return nil, nil
}
func (s *blockedStartupSnapshot) Save(context.Context, *contracts.GatewaySnapshot) error {
	close(s.entered)
	<-s.release
	return errors.New("snapshot write failed")
}

type startupBuildCatalog struct{ testfixture.Catalog }

func (f startupBuildCatalog) FindMCP(ctx context.Context, repo, mcp string) (*contracts.CatalogMcp, error) {
	item, err := f.Catalog.FindMCP(ctx, repo, mcp)
	if item != nil {
		item.Commit = "commit"
	}
	return item, err
}

type startupBuildExecutor struct {
	testfixture.BuildExecutor
	started chan struct{}
}

func (e startupBuildExecutor) Build(ctx context.Context, _ build.ExecutionInput, _ func(string)) (build.ExecutionResult, error) {
	close(e.started)
	<-ctx.Done()
	return build.ExecutionResult{}, ctx.Err()
}

func TestStartupDoesNotDispatchBeforeInitialPublicationSucceeds(t *testing.T) {
	ctx := context.Background()
	store := &blockedStartupSnapshot{entered: make(chan struct{}), release: make(chan struct{})}
	started := make(chan struct{})
	builds := build.NewManager(build.ManagerOptions{Store: database.NewFileDocStore("", func() build.BuildsDocument {
		return build.BuildsDocument{Jobs: map[string]contracts.BuildJob{"b": {ID: "b", RepoID: "repo-1", McpID: "svc-1", Phase: contracts.BuildQueued}}}
	}, nil), Executor: startupBuildExecutor{started: started}, Catalog: startupBuildCatalog{}, LogDirectory: t.TempDir()})
	plane := New(Options{Builds: builds, Gateway: gatewaycontrol.NewPublisher(store)})
	finished := make(chan error, 1)
	go func() { finished <- plane.Init(ctx) }()
	t.Cleanup(func() {
		close(store.release)
		<-finished
		if err := plane.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	select {
	case <-store.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("startup never reached publication")
	}
	select {
	case <-started:
		t.Fatal("job executed while startup publication could still fail")
	case <-time.After(30 * time.Millisecond):
	}
}
