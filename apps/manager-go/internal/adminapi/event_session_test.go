package adminapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/accounts"
	"github.com/mcp-platform/manager/internal/build"
	"github.com/mcp-platform/manager/internal/control"
	sourcecatalog "github.com/mcp-platform/manager/internal/source/catalog"
	statestore "github.com/mcp-platform/manager/internal/storage/state"
)

func TestRepositoryEventsRevalidateIdleSessions(t *testing.T) {
	for _, reason := range []string{"permissions", "logout", "disabled"} {
		t.Run(reason, func(t *testing.T) {
			f := newEventFixture(t)
			stream := openEventReader(t, f.api, f.projectCookie, "repo", "")
			stream.next(t, "ready")
			var err error
			switch reason {
			case "permissions":
				ids := []string{}
				_, err = f.accounts.Update(t.Context(), f.project.ID, accounts.UpdateInput{MCPIDs: &ids})
			case "disabled":
				enabled := false
				_, err = f.accounts.Update(t.Context(), f.project.ID, accounts.UpdateInput{Enabled: &enabled})
			case "logout":
				err = f.accounts.Logout(t.Context(), f.projectCookie.Value)
			}
			if err != nil {
				t.Fatal(err)
			}
			stream.next(t, "access-changed")
			select {
			case <-stream.closed:
			case <-time.After(time.Second):
				t.Fatal("revoked stream stayed open")
			}
		})
	}
}

func TestRepositoryEventsRejectBeforeOpeningStream(t *testing.T) {
	f := newEventFixture(t)
	for _, test := range []struct {
		path   string
		cookie *http.Cookie
		status int
	}{
		{"/api/events/repositories", nil, http.StatusUnauthorized},
		{"/api/events/repositories?repoId=hidden", f.projectCookie, http.StatusNotFound},
	} {
		request := httptest.NewRequest(http.MethodGet, test.path, nil)
		if test.cookie != nil {
			request.AddCookie(test.cookie)
		}
		response := httptest.NewRecorder()
		f.api.Handler().ServeHTTP(response, request)
		if response.Code != test.status || response.Header().Get("Content-Type") == "text/event-stream" {
			t.Fatalf("%d %s", response.Code, response.Body.String())
		}
	}
	f.fixture.configure(func(options *control.Options) {
		options.Builds = build.New(build.Options{Store: struct {
			statestore.Store[build.Document]
		}{f.builds}})
	})
	request := httptest.NewRequest(http.MethodGet, "/api/events/repositories?repoId=repo", nil)
	request.AddCookie(f.projectCookie)
	response := httptest.NewRecorder()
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
	r := httptest.NewRequest(http.MethodGet, "/api/repositories/events", nil)
	r.AddCookie(f.adminCookie)
	w := httptest.NewRecorder()
	f.api.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusOK || decodeObject(t, w)["spec"].(map[string]any)["id"] != "events" {
		t.Fatalf("repository named events became unreachable: %d %s", w.Code, w.Body.String())
	}
}
