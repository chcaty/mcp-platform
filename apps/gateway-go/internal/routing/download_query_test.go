package routing

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDownloadPreservesTargetQuery(t *testing.T) {
	var gotPath, gotQuery, gotRequestURI string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotRequestURI = r.RequestURI
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	proxy := NewDownloadProxy([]string{dlKey})
	for _, target := range []string{"/file?token=abc", "/file%2Fpart?token=a%2Bb&version=2"} {
		request := httptest.NewRequest(http.MethodGet, signedDownloadURL(t, dlKey, "srv", target, time.Now().Add(time.Hour).Unix()), nil)
		response := httptest.NewRecorder()
		proxy.ServeDownload(response, request, "srv", func(string) (string, map[string]string, error) { return upstream.URL + "/mcp?old=1", nil, nil })
		if response.Code != http.StatusOK || gotRequestURI != target {
			t.Fatalf("target=%q response=%d path=%q query=%q requestURI=%q", target, response.Code, gotPath, gotQuery, gotRequestURI)
		}
	}
}
