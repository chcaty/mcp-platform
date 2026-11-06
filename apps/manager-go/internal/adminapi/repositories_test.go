package adminapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCreateOnlyRepositoryRegistration(t *testing.T) {
	f := newAPIFixture(t, false)
	const body = `{"displayName":"Replacement","url":"https://example.test/replacement.git","auth":"https-token","ref":"main","enabled":false}`
	for _, tc := range []struct {
		id         string
		createOnly bool
		status     int
	}{
		{"repo-1", true, http.StatusPreconditionFailed},
		{"repo-new", true, http.StatusOK},
		{"repo-new", true, http.StatusPreconditionFailed},
		{"repo-1", false, http.StatusOK},
	} {
		req := httptest.NewRequest(http.MethodPut, "/api/repositories/"+tc.id, strings.NewReader(body))
		if tc.createOnly {
			req.Header.Set("If-None-Match", "*")
		}
		w := httptest.NewRecorder()
		f.api.Handler().ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Fatalf("PUT %s createOnly=%v returned %d: %s", tc.id, tc.createOnly, w.Code, w.Body.String())
		}
		if tc.id == "repo-1" && tc.createOnly {
			got, err := f.plane.Catalog().Get(t.Context(), tc.id)
			if err != nil || got == nil || got.Spec.URL != "https://example.com/one.git" {
				t.Fatalf("registered repository changed: %+v, %v", got, err)
			}
		}
	}
}
