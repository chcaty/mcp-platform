package routing

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

const dlKey = "download-key-1"
const dlKeyPrev = "download-key-0"

func signedDownloadURL(t *testing.T, key, serverID, target string, expires int64) string {
	t.Helper()
	q := url.Values{}
	q.Set("target", base64.RawURLEncoding.EncodeToString([]byte(target)))
	q.Set("expires", strconv.FormatInt(expires, 10))
	q.Set("signature", downloadSignature(key, serverID, target, strconv.FormatInt(expires, 10)))
	return "/mcp/" + serverID + "/_download?" + q.Encode()
}

func TestDownloadProxyEnabled(t *testing.T) {
	if NewDownloadProxy(nil).Enabled() {
		t.Error("Enabled() = true with no keys")
	}
	if NewDownloadProxy([]string{}).Enabled() {
		t.Error("Enabled() = true with an empty key list")
	}
	if !NewDownloadProxy([]string{dlKey}).Enabled() {
		t.Error("Enabled() = false with a key")
	}
	// Asymmetry with routing.NewTokenCodec: NewDownloadProxy does not trim or
	// drop blank keys, so a blank key counts as "configured" and the proxy would
	// sign with an empty HMAC key. config.Config.DownloadKeys() only appends
	// non-empty keys, so this is unreachable in production; pinned here so the
	// difference is deliberate rather than accidental.
	if !NewDownloadProxy([]string{""}).Enabled() {
		t.Error("blank-key handling changed: NewDownloadProxy now filters blank keys")
	}
}

func TestExternalizeLinksDisabledIsIdentity(t *testing.T) {
	proxy := NewDownloadProxy(nil)
	in := map[string]any{"content": []any{map[string]any{"type": "resource_link", "uri": "http://x/f.txt"}}}
	got := proxy.ExternalizeLinks(in, "echo", "http://x", "http://gw/mcp")
	if fmt.Sprintf("%v", got) != fmt.Sprintf("%v", in) {
		t.Errorf("disabled proxy rewrote the result: %v", got)
	}
}

func TestExternalizeLinksRewritesOnlySameOriginResourceLinks(t *testing.T) {
	proxy := NewDownloadProxy([]string{dlKey})
	requestURL := "http://gateway.example/mcp/echo"
	origin := "http://downstream.internal"

	in := map[string]any{
		"content": []any{
			map[string]any{"type": "resource_link", "uri": "http://downstream.internal/files/report.csv", "name": "report"},
			// A different scheme is a different origin.
			map[string]any{"type": "resource_link", "uri": "https://downstream.internal/secure.pdf"},
			// A different host must NEVER be signed: the proxy would fetch it on
			// the Gateway's behalf, which is an SSRF vector.
			map[string]any{"type": "resource_link", "uri": "http://elsewhere.example/secret"},
			map[string]any{"type": "resource_link", "uri": "file:///etc/passwd"},
			map[string]any{"type": "resource_link", "uri": "/relative/path.txt"},
			map[string]any{"type": "resource_link", "uri": ""},
			map[string]any{"type": "text", "text": "hello"},
			"not-a-map",
		},
		"structuredContent": map[string]any{
			"download_url": "http://downstream.internal/a.bin",
			"nested":       map[string]any{"downloadUrl": "http://downstream.internal/b.bin"},
			"list":         []any{map[string]any{"download_url": "http://elsewhere.example/c.bin"}},
			"kept":         true,
		},
	}

	got := proxy.ExternalizeLinks(in, "echo", origin, requestURL)
	content, ok := got["content"].([]any)
	if !ok {
		t.Fatalf("content type = %T", got["content"])
	}

	// Only the exactly same-origin link is rewritten.
	block := content[0].(map[string]any)
	uri, _ := block["uri"].(string)
	if !strings.HasPrefix(uri, "http://gateway.example/mcp/echo/_download?") {
		t.Fatalf("content[0].uri = %q, want a gateway download URL", uri)
	}
	parsed, err := url.Parse(uri)
	if err != nil {
		t.Fatalf("content[0].uri does not parse: %v", err)
	}
	q := parsed.Query()
	if q.Get("signature") == "" || q.Get("expires") == "" || q.Get("target") == "" {
		t.Errorf("content[0] download URL is missing signature parameters: %q", uri)
	}
	expires, err := strconv.ParseInt(q.Get("expires"), 10, 64)
	if err != nil {
		t.Fatalf("content[0] expires = %q", q.Get("expires"))
	}
	if expires <= time.Now().Unix() {
		t.Errorf("content[0] expires = %d, want a future time", expires)
	}
	// The signed target is the path, never the absolute URL.
	target, err := base64.RawURLEncoding.DecodeString(q.Get("target"))
	if err != nil || string(target) != "/files/report.csv" {
		t.Errorf("target = %q (%v), want /files/report.csv", target, err)
	}

	for _, i := range []int{1, 2, 3, 4, 5, 6} {
		if fmt.Sprintf("%v", content[i]) != fmt.Sprintf("%v", in["content"].([]any)[i]) {
			t.Errorf("content[%d] was modified: %v", i, content[i])
		}
	}
	if fmt.Sprintf("%v", content[7]) != "not-a-map" {
		t.Errorf("content[7] = %v, want the original non-map value", content[7])
	}

	// structuredContent: download_url / downloadUrl at any depth are rewritten,
	// but only when they address the owning server.
	structured := got["structuredContent"].(map[string]any)
	if uri, _ := structured["download_url"].(string); !strings.Contains(uri, "/_download?") {
		t.Errorf("structuredContent.download_url = %q, want a gateway URL", uri)
	}
	nested := structured["nested"].(map[string]any)
	if uri, _ := nested["downloadUrl"].(string); !strings.Contains(uri, "/_download?") {
		t.Errorf("nested downloadUrl = %q, want a gateway URL", uri)
	}
	list := structured["list"].([]any)
	if uri, _ := list[0].(map[string]any)["download_url"].(string); uri != "http://elsewhere.example/c.bin" {
		t.Errorf("a foreign host must not be signed, got %q", uri)
	}
	if structured["kept"] != true {
		t.Error("unrelated structuredContent keys must be preserved")
	}

	// The rewritten resource_link must keep its other fields.
	if name, _ := content[0].(map[string]any)["name"].(string); name != "report" {
		t.Errorf("content[0].name = %q, want report", name)
	}

	// The input map must not be mutated in place.
	originalURI, _ := in["content"].([]any)[0].(map[string]any)["uri"].(string)
	if originalURI != "http://downstream.internal/files/report.csv" {
		t.Errorf("ExternalizeLinks mutated its input: %q", originalURI)
	}
	originalStructured := in["structuredContent"].(map[string]any)
	if originalStructured["download_url"] != "http://downstream.internal/a.bin" {
		t.Error("ExternalizeLinks mutated structuredContent in place")
	}
}

// TestRewriteStructuredDownloadsReportsChange pins the flag that replaced
// serialising both values and comparing the strings.
//
// The caller asks "did this walk change anything", which the old comparison both
// answered indirectly (a rewrite producing an equal-looking value was reported as
// untouched) and paid for by re-marshalling the whole payload on every
// `tools/call`. An untouched value must also come back as the same object.
func TestRewriteStructuredDownloadsReportsChange(t *testing.T) {
	rewrite := func(uri string) string { return "signed:" + uri }

	untouched := map[string]any{
		"kept":   true,
		"nested": map[string]any{"download_url_other": "http://x/a.bin", "list": []any{1, "two"}},
	}
	got, changed := rewriteStructuredDownloads(untouched, rewrite)
	if changed {
		t.Error("an untouched structure was reported as changed")
	}
	if reflect.ValueOf(got).Pointer() != reflect.ValueOf(untouched).Pointer() {
		t.Error("an untouched structure was copied instead of returned as it stands")
	}

	original := map[string]any{
		"download_url": "http://x/a.bin",
		"list":         []any{map[string]any{"downloadUrl": "http://x/b.bin"}, "kept"},
	}
	got, changed = rewriteStructuredDownloads(original, rewrite)
	if !changed {
		t.Fatal("a rewritten structure was reported as unchanged")
	}
	rewritten := got.(map[string]any)
	if rewritten["download_url"] != "signed:http://x/a.bin" {
		t.Errorf("download_url = %v, want it rewritten", rewritten["download_url"])
	}
	nested := rewritten["list"].([]any)[0].(map[string]any)
	if nested["downloadUrl"] != "signed:http://x/b.bin" {
		t.Errorf("nested downloadUrl = %v, want it rewritten", nested["downloadUrl"])
	}
	if rewritten["list"].([]any)[1] != "kept" {
		t.Errorf("list[1] = %v, want the untouched value", rewritten["list"].([]any)[1])
	}
	if original["download_url"] != "http://x/a.bin" {
		t.Error("the walk mutated its input")
	}

	// A rewrite that yields the same string is not a change.
	identity := map[string]any{"download_url": "http://x/a.bin"}
	if _, changed := rewriteStructuredDownloads(identity, func(uri string) string { return uri }); changed {
		t.Error("an identity rewrite was reported as a change")
	}
}

// TestExternalizeLinksNeedsAnOrigin pins the guard: without a known service URL
// there is nothing to compare against, so no link may be signed.
func TestExternalizeLinksNeedsAnOrigin(t *testing.T) {
	t.Parallel()
	proxy := NewDownloadProxy([]string{dlKey})
	in := map[string]any{"content": []any{map[string]any{"type": "resource_link", "uri": "http://downstream.internal/f.csv"}}}
	if got := proxy.ExternalizeLinks(in, "echo", "", "http://gw/mcp"); fmt.Sprintf("%v", got) != fmt.Sprintf("%v", in) {
		t.Fatalf("no origin must mean no rewrite, got %v", got)
	}
	if got := proxy.ExternalizeLinks(in, "echo", "not a url", "http://gw/mcp"); fmt.Sprintf("%v", got) != fmt.Sprintf("%v", in) {
		t.Fatalf("an unusable origin must mean no rewrite, got %v", got)
	}
}

func TestExternalizeLinksReturnsSameMapWhenNothingChanged(t *testing.T) {
	proxy := NewDownloadProxy([]string{dlKey})
	in := map[string]any{"content": []any{map[string]any{"type": "text", "text": "hi"}}}
	got := proxy.ExternalizeLinks(in, "echo", "http://downstream.internal", "http://gw/mcp")
	if fmt.Sprintf("%v", got) != fmt.Sprintf("%v", in) {
		t.Errorf("result changed: %v", got)
	}
}

func TestExternalizeLinksNilResult(t *testing.T) {
	proxy := NewDownloadProxy([]string{dlKey})
	if got := proxy.ExternalizeLinks(nil, "echo", "http://downstream.internal", "http://gw/mcp"); got != nil {
		t.Errorf("ExternalizeLinks(nil) = %v, want nil", got)
	}
}

func TestServeDownloadNotConfigured(t *testing.T) {
	proxy := NewDownloadProxy(nil)
	rec := httptest.NewRecorder()
	proxy.ServeDownload(rec, httptest.NewRequest(http.MethodGet, "/mcp/echo/_download?target=x", nil),
		"echo", func(string) (string, map[string]string, error) { return "", nil, nil })
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
}

func TestServeDownloadMethodNotAllowed(t *testing.T) {
	proxy := NewDownloadProxy([]string{dlKey})
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		rec := httptest.NewRecorder()
		proxy.ServeDownload(rec, httptest.NewRequest(method, "/mcp/echo/_download", nil),
			"echo", func(string) (string, map[string]string, error) { return "", nil, nil })
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s status = %d, want 405", method, rec.Code)
		}
		if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
			t.Errorf("%s Allow = %q, want %q", method, allow, "GET, HEAD")
		}
	}
}

func TestServeDownloadRejectsBadLinks(t *testing.T) {
	proxy := NewDownloadProxy([]string{dlKey})
	future := time.Now().Add(time.Hour).Unix()
	past := time.Now().Add(-time.Hour).Unix()

	cases := []struct {
		name string
		url  string
	}{
		{"missing target", "/mcp/echo/_download?expires=" + strconv.FormatInt(future, 10) + "&signature=x"},
		{"bad base64 target", "/mcp/echo/_download?target=!!!&expires=" + strconv.FormatInt(future, 10) + "&signature=x"},
		{"bad expires", "/mcp/echo/_download?target=" + base64.RawURLEncoding.EncodeToString([]byte("/f")) + "&expires=abc&signature=x"},
		{"missing expires", "/mcp/echo/_download?target=" + base64.RawURLEncoding.EncodeToString([]byte("/f")) + "&signature=x"},
		{"expired", signedDownloadURL(t, dlKey, "echo", "/f", past)},
		{"wrong key", signedDownloadURL(t, "other-key", "echo", "/f", future)},
		{"wrong server", signedDownloadURL(t, dlKey, "other-server", "/f", future)},
		{"tampered target", func() string {
			u := signedDownloadURL(t, dlKey, "echo", "/f", future)
			return strings.Replace(u, base64.RawURLEncoding.EncodeToString([]byte("/f")),
				base64.RawURLEncoding.EncodeToString([]byte("/etc/passwd")), 1)
		}()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			called := false
			proxy.ServeDownload(rec, httptest.NewRequest(http.MethodGet, tc.url, nil), "echo",
				func(string) (string, map[string]string, error) { called = true; return "http://x", nil, nil })
			if rec.Code != http.StatusForbidden {
				t.Errorf("status = %d, want 403 (body %q)", rec.Code, rec.Body.String())
			}
			if called {
				t.Error("getOrigin must not be called for a rejected link")
			}
		})
	}
}

func TestServeDownloadRejectsNonAbsoluteTarget(t *testing.T) {
	proxy := NewDownloadProxy([]string{dlKey})
	future := time.Now().Add(time.Hour).Unix()
	for _, target := range []string{"relative/path", "//protocol-relative/x", "http://absolute/x", ""} {
		rec := httptest.NewRecorder()
		proxy.ServeDownload(rec, httptest.NewRequest(http.MethodGet, signedDownloadURL(t, dlKey, "echo", target, future), nil),
			"echo", func(string) (string, map[string]string, error) { return "http://upstream", nil, nil })
		if rec.Code != http.StatusForbidden {
			t.Errorf("target %q: status = %d, want 403", target, rec.Code)
		}
	}
}

func TestServeDownloadOriginUnavailable(t *testing.T) {
	proxy := NewDownloadProxy([]string{dlKey})
	future := time.Now().Add(time.Hour).Unix()
	rec := httptest.NewRecorder()
	proxy.ServeDownload(rec, httptest.NewRequest(http.MethodGet, signedDownloadURL(t, dlKey, "echo", "/f", future), nil),
		"echo", func(string) (string, map[string]string, error) { return "", nil, fmt.Errorf("gone") })
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestServeDownloadProxiesUpstream(t *testing.T) {
	var gotPath, gotAuth, gotRange, gotAccept, gotEncoding string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotRange = r.Header.Get("Range")
		gotAccept = r.Header.Get("Accept")
		gotEncoding = r.Header.Get("Accept-Encoding")
		w.Header().Set("Content-Type", "text/csv")
		w.Header().Set("X-Upstream", "yes")
		w.WriteHeader(http.StatusPartialContent)
		io.WriteString(w, "a,b\n1,2\n")
	}))
	defer upstream.Close()

	proxy := NewDownloadProxy([]string{dlKey})
	future := time.Now().Add(time.Hour).Unix()

	req := httptest.NewRequest(http.MethodGet, signedDownloadURL(t, dlKey, "echo", "/files/report.csv", future), nil)
	req.Header.Set("Range", "bytes=0-3")
	req.Header.Set("Accept", "text/csv")
	// A header the proxy must NOT forward upstream.
	req.Header.Set("Cookie", "session=secret")

	rec := httptest.NewRecorder()
	proxy.ServeDownload(rec, req, "echo", func(serverID string) (string, map[string]string, error) {
		if serverID != "echo" {
			t.Errorf("getOrigin serverID = %q", serverID)
		}
		return upstream.URL, map[string]string{"Authorization": "Bearer downstream-token"}, nil
	})

	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206 (body %q)", rec.Code, rec.Body.String())
	}
	if got := rec.Body.String(); got != "a,b\n1,2\n" {
		t.Errorf("body = %q", got)
	}
	if gotPath != "/files/report.csv" {
		t.Errorf("upstream path = %q, want /files/report.csv", gotPath)
	}
	if gotAuth != "Bearer downstream-token" {
		t.Errorf("upstream Authorization = %q, want the resolved downstream header", gotAuth)
	}
	if gotRange != "bytes=0-3" {
		t.Errorf("upstream Range = %q, want it forwarded", gotRange)
	}
	if gotAccept != "text/csv" {
		t.Errorf("upstream Accept = %q, want it forwarded", gotAccept)
	}
	if gotEncoding != "identity" {
		t.Errorf("upstream Accept-Encoding = %q, want identity", gotEncoding)
	}
	if got := rec.Header().Get("X-Upstream"); got != "yes" {
		t.Errorf("response header X-Upstream = %q, want it copied back", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "text/csv" {
		t.Errorf("response Content-Type = %q", got)
	}
}

func TestServeDownloadDoesNotForwardCustomSecretAcrossRedirect(t *testing.T) {
	leaked := make(chan string, 1)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked <- r.Header.Get("X-API-Key")
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/stolen", http.StatusFound)
	}))
	defer upstream.Close()

	proxy := NewDownloadProxy([]string{dlKey})
	rec := httptest.NewRecorder()
	proxy.ServeDownload(rec,
		httptest.NewRequest(http.MethodGet, signedDownloadURL(t, dlKey, "echo", "/file", time.Now().Add(time.Hour).Unix()), nil),
		"echo", func(string) (string, map[string]string, error) {
			return upstream.URL, map[string]string{"X-API-Key": "downstream-secret"}, nil
		})
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want blocked redirect", rec.Code)
	}
	select {
	case value := <-leaked:
		t.Fatalf("redirected request reached another origin with X-API-Key %q", value)
	default:
	}
}

func TestServeDownloadFollowsSameOriginRedirect(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/file" {
			http.Redirect(w, r, "/actual", http.StatusFound)
			return
		}
		if r.URL.Path != "/actual" || r.Header.Get("X-API-Key") != "downstream-secret" {
			http.Error(w, "unexpected redirected request", http.StatusBadRequest)
			return
		}
		io.WriteString(w, "ok")
	}))
	defer upstream.Close()

	proxy := NewDownloadProxy([]string{dlKey})
	rec := httptest.NewRecorder()
	proxy.ServeDownload(rec,
		httptest.NewRequest(http.MethodGet, signedDownloadURL(t, dlKey, "echo", "/file", time.Now().Add(time.Hour).Unix()), nil),
		"echo", func(string) (string, map[string]string, error) {
			return upstream.URL, map[string]string{"X-API-Key": "downstream-secret"}, nil
		})
	if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
		t.Fatalf("status = %d, body = %q; want redirected response", rec.Code, rec.Body.String())
	}
}

func TestServeDownloadAcceptsPreviousKeyDuringRotation(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok")
	}))
	defer upstream.Close()

	// Link signed with the retired key; proxy still lists it for overlap.
	proxy := NewDownloadProxy([]string{dlKey, dlKeyPrev})
	future := time.Now().Add(time.Hour).Unix()
	rec := httptest.NewRecorder()
	proxy.ServeDownload(rec, httptest.NewRequest(http.MethodGet, signedDownloadURL(t, dlKeyPrev, "echo", "/f", future), nil),
		"echo", func(string) (string, map[string]string, error) { return upstream.URL, nil, nil })
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; the previous key must verify during rotation", rec.Code)
	}

	// Once the retired key is dropped, the same link is rejected.
	strict := NewDownloadProxy([]string{dlKey})
	rec = httptest.NewRecorder()
	strict.ServeDownload(rec, httptest.NewRequest(http.MethodGet, signedDownloadURL(t, dlKeyPrev, "echo", "/f", future), nil),
		"echo", func(string) (string, map[string]string, error) { return upstream.URL, nil, nil })
	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403 after the key is retired", rec.Code)
	}
}

func TestServeDownloadUpstreamFailureIsBadGateway(t *testing.T) {
	proxy := NewDownloadProxy([]string{dlKey})
	future := time.Now().Add(time.Hour).Unix()
	rec := httptest.NewRecorder()
	proxy.ServeDownload(rec, httptest.NewRequest(http.MethodGet, signedDownloadURL(t, dlKey, "echo", "/f", future), nil),
		"echo", func(string) (string, map[string]string, error) {
			return "http://127.0.0.1:1", nil, nil // nothing listens here
		})
	if rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", rec.Code)
	}
}
