package routing

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestExternalizedDownloadRetainsEscapedPath(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(r.RequestURI)) }))
	defer upstream.Close()
	proxy := NewDownloadProxy([]string{dlKey})
	for _, path := range []string{"/file%2Fpart?a=b", "/file%3Fpart?token=a%2Bb", "/file%23part", "/file%25part", "?attachment=id"} {
		input := map[string]any{"structuredContent": map[string]any{"download_url": upstream.URL + path}}
		output := proxy.ExternalizeLinks(input, "server", upstream.URL, "http://gateway/mcp")
		uri := output["structuredContent"].(map[string]any)["download_url"].(string)
		response := httptest.NewRecorder()
		proxy.ServeDownload(response, httptest.NewRequest(http.MethodGet, uri, nil), "server", func(string) (string, map[string]string, error) { return upstream.URL, nil, nil })
		want := path
		if strings.HasPrefix(want, "?") {
			want = "/" + want
		}
		if response.Code != 200 || response.Body.String() != want {
			t.Errorf("download %q became %q (HTTP %d)", path, response.Body.String(), response.Code)
		}
	}
}

func TestExternalizedLinkDoesNotIncludeGatewayRequestSecrets(t *testing.T) {
	proxy := NewDownloadProxy([]string{dlKey})
	input := map[string]any{"structuredContent": map[string]any{"download_url": "http://downstream/file"}}
	output := proxy.ExternalizeLinks(input, "server", "http://downstream", "http://user:password@gateway/mcp?private=token#fragment")
	uri := output["structuredContent"].(map[string]any)["download_url"].(string)
	parsed, err := url.Parse(uri)
	if err != nil || parsed.User != nil || parsed.Fragment != "" || parsed.Query().Get("private") != "" {
		t.Fatalf("signed link retained gateway request credentials: %s (%v)", uri, err)
	}
	if len(parsed.Query()) != 3 {
		t.Fatalf("unexpected signed link parameters: %v", parsed.Query())
	}
}

var rewrittenBenchmarkResult map[string]any

func BenchmarkExternalizeLinksUnchanged(b *testing.B) {
	rows := make([]any, 1000)
	for i := range rows {
		rows[i] = map[string]any{"name": "record", "nested": map[string]any{"quantity": 1, "description": "ordinary data"}}
	}
	input := map[string]any{"content": []any{map[string]any{"type": "text", "text": "ready"}}, "structuredContent": map[string]any{"rows": rows}}
	proxy := NewDownloadProxy([]string{dlKey})
	b.ReportAllocs()
	for b.Loop() {
		rewrittenBenchmarkResult = proxy.ExternalizeLinks(input, "server", "http://downstream", "http://gateway/mcp")
	}
}
