package adminapi

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/accounts"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/catalog"
	"github.com/mcp-platform/manager/internal/control"
	"github.com/mcp-platform/manager/internal/database"
	"github.com/mcp-platform/manager/internal/pipeline"
	"github.com/mcp-platform/manager/internal/runtime"
)

type eventFixture struct {
	api                        *API
	fixture                    *apiFixture
	accounts                   *accounts.Service
	project                    *accounts.Account
	adminCookie, projectCookie *http.Cookie
	builds                     *database.DocStore[build.BuildsDocument]
	deployments                *database.DocStore[runtime.DeploymentsDocument]
	pipelines                  *database.DocStore[pipeline.PipelinesDocument]
	catalog                    *database.DocStore[catalog.CatalogDocument]
}

func newEventFixture(t *testing.T) *eventFixture {
	t.Helper()
	f := newAPIFixture(t, false)
	x := &eventFixture{fixture: f}
	x.builds = database.NewFileDocStore("", func() build.BuildsDocument {
		return build.BuildsDocument{Jobs: map[string]contracts.BuildJob{"b": {ID: "b", RepoID: "repo", McpID: "visible", Phase: contracts.BuildDone}}}
	}, nil)
	x.deployments = database.NewFileDocStore("", func() runtime.DeploymentsDocument {
		return runtime.DeploymentsDocument{Deployments: map[string]contracts.Deployment{"d": {ID: "d", RepoID: "repo", McpID: "visible", State: contracts.DeploymentHealthy}}}
	}, nil)
	x.pipelines = database.NewFileDocStore("", func() pipeline.PipelinesDocument {
		return pipeline.PipelinesDocument{Pipelines: map[string]contracts.Pipeline{"p": {ID: "p", RepoID: "repo", McpID: "visible", Phase: contracts.PipelineDone}}}
	}, nil)
	x.catalog = database.NewFileDocStore("", func() catalog.CatalogDocument {
		repo := contracts.RepositorySpec{ID: "repo", URL: "https://example.test/repo.git", Ref: "main", Enabled: true}
		hidden := contracts.RepositorySpec{ID: "hidden", URL: "https://example.test/hidden.git", Ref: "main", Enabled: true}
		return catalog.CatalogDocument{Repositories: map[string]contracts.RepositorySpec{"repo": repo, "hidden": hidden}, Checkouts: map[string]catalog.CatalogEntry{
			"repo":   {Spec: repo, Checkout: &contracts.RepositoryCheckout{Commit: "head"}, Mcps: map[string]contracts.CatalogMcp{"visible": {ID: "visible", RepoID: "repo"}, "private": {ID: "private", RepoID: "repo"}}},
			"hidden": {Spec: hidden, Checkout: &contracts.RepositoryCheckout{Commit: "head"}, Mcps: map[string]contracts.CatalogMcp{"other": {ID: "other", RepoID: "hidden"}}},
		}}
	}, catalog.NormalizeCatalogDocument)
	f.configure(func(options *control.Options) {
		options.Builds = build.NewManager(build.ManagerOptions{Store: x.builds})
	})
	f.configure(func(options *control.Options) {
		options.Deployments = runtime.NewDeploymentManager(runtime.DeploymentManagerOptions{Store: x.deployments})
	})
	f.configure(func(options *control.Options) {
		options.Pipelines = pipeline.NewManager(pipeline.Options{Store: x.pipelines})
	})
	f.configure(func(options *control.Options) { options.Catalog = catalog.New(catalog.Options{Store: x.catalog}) })
	ctx := t.Context()
	if _, err := x.builds.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := x.deployments.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := x.pipelines.Load(ctx); err != nil {
		t.Fatal(err)
	}
	x.accounts = accounts.New(accounts.NewFileRepository(""))
	if err := x.accounts.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := x.accounts.Setup(ctx, accounts.CreateInput{Username: "admin", Password: "test-password"}); err != nil {
		t.Fatal(err)
	}
	var err error
	x.project, err = x.accounts.Create(ctx, accounts.CreateInput{Username: "project", Password: "test-password", Enabled: true, Role: accounts.RoleProject, MCPIDs: []string{"visible"}})
	if err != nil {
		t.Fatal(err)
	}
	_, adminToken, err := x.accounts.Login(ctx, "admin", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	_, projectToken, err := x.accounts.Login(ctx, "project", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	x.adminCookie = &http.Cookie{Name: apiSessionCookie, Value: adminToken}
	x.projectCookie = &http.Cookie{Name: apiSessionCookie, Value: projectToken}
	x.api = New(Options{Plane: f.plane, Accounts: x.accounts})
	f.api = x.api
	x.api.eventHeartbeat = 25 * time.Millisecond
	return x
}

type eventFrame struct{ Kind, ID, Data string }
type eventReader struct {
	frames chan eventFrame
	closed chan struct{}
	close  func()
}

func openEventReader(t *testing.T, api *API, cookie *http.Cookie, repoID, lastID string) *eventReader {
	t.Helper()
	server := httptest.NewServer(api.Handler())
	ctx, cancel := context.WithCancel(t.Context())
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/events/repositories?repoId="+repoID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	request.Header.Set("Last-Event-ID", lastID)
	response, err := (&http.Client{Timeout: 4 * time.Second}).Do(request)
	if err != nil {
		cancel()
		server.Close()
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		cancel()
		server.Close()
		t.Fatalf("stream status %d", response.StatusCode)
	}
	reader := &eventReader{frames: make(chan eventFrame, 16), closed: make(chan struct{})}
	reader.close = func() { cancel(); response.Body.Close(); server.Close() }
	t.Cleanup(reader.close)
	go func() {
		defer close(reader.closed)
		scanner := bufio.NewScanner(response.Body)
		frame := eventFrame{}
		for scanner.Scan() {
			line := scanner.Text()
			if line == "" {
				if frame.Kind != "" {
					select {
					case reader.frames <- frame:
					case <-ctx.Done():
						return
					}
				}
				frame = eventFrame{}
				continue
			}
			if strings.HasPrefix(line, "event: ") {
				frame.Kind = strings.TrimPrefix(line, "event: ")
			}
			if strings.HasPrefix(line, "id: ") {
				frame.ID = strings.TrimPrefix(line, "id: ")
			}
			if strings.HasPrefix(line, "data: ") {
				frame.Data = strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	return reader
}

func (reader *eventReader) next(t *testing.T, kind string) apiRepositoryEvent {
	t.Helper()
	select {
	case frame := <-reader.frames:
		if frame.Kind != kind {
			t.Fatalf("event %s, want %s: %s", frame.Kind, kind, frame.Data)
		}
		var event apiRepositoryEvent
		if err := json.Unmarshal([]byte(frame.Data), &event); err != nil {
			t.Fatal(err)
		}
		if (kind == "ready" || kind == "changed") && event.Revision != frame.ID {
			t.Fatal("event ID differs from scoped version")
		}
		return event
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for " + kind)
	}
	return apiRepositoryEvent{}
}

func (reader *eventReader) quiet(t *testing.T) {
	t.Helper()
	select {
	case frame := <-reader.frames:
		t.Fatalf("unexpected event %s: %s", frame.Kind, frame.Data)
	case <-time.After(100 * time.Millisecond):
	}
}
