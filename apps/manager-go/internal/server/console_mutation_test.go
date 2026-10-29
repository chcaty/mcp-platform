package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConsoleMutationRejectsCrossSiteAndFormBodies(t *testing.T) {
	for _, test := range []struct {
		name, media, site string
		want              int
	}{
		{"console JSON", "application/json", "same-origin", 200},
		{"proxy JSON", "application/json", "same-site", 200},
		{"cross-site JSON", "application/json", "cross-site", 403},
		{"cross-site form", "application/x-www-form-urlencoded", "cross-site", 403},
		{"plain text form", "text/plain", "", 415},
		{"missing type", "", "", 415},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/api/builds", strings.NewReader(`{}`))
			r.Header.Set("Content-Type", test.media)
			r.Header.Set("Sec-Fetch-Site", test.site)
			w := httptest.NewRecorder()
			allowed := allowConsoleMutation(w, r)
			if allowed != (test.want == 200) || w.Code != test.want {
				t.Fatalf("allowed=%v status=%d", allowed, w.Code)
			}
		})
	}
}
