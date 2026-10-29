package adminapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/control"
	sourcecatalog "github.com/mcp-platform/manager/internal/source/catalog"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

func TestRepositoryEventsRejectModelGrantBeforeOpeningStream(t *testing.T) {
	f := newEventFixture(t)
	for _, path := range []string{"/api/events/repositories", "/api/events/repositories?repoId=repo"} {
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request = request.WithContext(withManagementGrant(ctx, scopedTestGrant("visible")))
		response := httptest.NewRecorder()
		f.api.Handler().ServeHTTP(response, request)
		cancel()
		if response.Code != http.StatusForbidden || response.Header().Get("Content-Type") == "text/event-stream" {
			t.Fatalf("model opened Console stream: %d %s", response.Code, response.Body.String())
		}
	}
}

func TestRepositoryEventsRejectBeforeOpeningStream(t *testing.T) {
	f := newEventFixture(t)
	request := httptest.NewRequest(http.MethodGet, "/api/events/repositories?repoId=missing", nil)
	response := httptest.NewRecorder()
	f.api.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusNotFound || response.Header().Get("Content-Type") == "text/event-stream" {
		t.Fatalf("unknown repository opened stream: %d %s", response.Code, response.Body.String())
	}
	f.fixture.configure(func(options *control.Options) {
		options.Builds = build.New(build.Options{Store: struct {
			statestore.Store[build.Document]
		}{f.builds}})
	})
	request = httptest.NewRequest(http.MethodGet, "/api/events/repositories?repoId=repo", nil)
	response = httptest.NewRecorder()
	f.api.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("unsupported store advertised a stream: %d %s", response.Code, response.Body.String())
	}
}

func TestEventRouteDoesNotReserveRepositoryIDs(t *testing.T) {
	f := newEventFixture(t)
	if _, err := f.catalog.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.catalog.Mutate(t.Context(), func(d *sourcecatalog.Document) error {
		d.Repositories["events"] = contracts.RepositorySpec{ID: "events", URL: "https://example.test/events.git", Ref: "main"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/repositories/events", nil)
	response := httptest.NewRecorder()
	f.api.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || decodeObject(t, response)["spec"].(map[string]any)["id"] != "events" {
		t.Fatalf("repository named events became unreachable: %d %s", response.Code, response.Body.String())
	}
}
