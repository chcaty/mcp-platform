package sandbox

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func newSandbox(t *testing.T, options Options) *Server {
	t.Helper()
	if len(options.Keys) == 0 {
		options.Keys = []string{"test-secret"}
	}
	server, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	return server
}

func TestIssueURLSeparatesPublishedAndBoundOrigins(t *testing.T) {
	cases := []struct {
		name    string
		options Options
		host    string
		want    string
		reject  bool
	}{
		{"existing Gateway", Options{PublicBaseURL: "http://192.0.2.10:8090"}, "http://192.0.2.10:5173", "http://192.0.2.10:8090", false},
		{"published Gateway port", Options{PublicBaseURL: "http://machine:30091"}, "http://machine:30080", "http://machine:30091", false},
		{"HTTPS reverse proxy", Options{PublicBaseURL: "https://gateway.example.com"}, "https://console.example.com", "https://gateway.example.com", false},
		{"same origin", Options{PublicBaseURL: "https://console.example.com"}, "https://console.example.com", "", true},
		{"mixed content", Options{PublicBaseURL: "http://gateway.example.com"}, "https://console.example.com", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			address, err := newSandbox(t, tc.options).IssueURL(Policy{HostOrigin: tc.host})
			if tc.reject {
				if err == nil {
					t.Fatal("accepted unsafe origin")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			parsed, _ := url.Parse(address)
			if parsed.Scheme+"://"+parsed.Host != tc.want || parsed.Path != ProxyPath {
				t.Fatalf("URL=%s", address)
			}
		})
	}
}

func TestViewUsesSignedHTTPPolicyAndOpaqueProxy(t *testing.T) {
	server := newSandbox(t, Options{PublicBaseURL: "https://sandbox.example"})
	address, err := server.IssueURL(Policy{HostOrigin: "https://console.example", CSP: map[string][]string{"connectDomains": {"https://api.example"}}, Permissions: map[string]json.RawMessage{"camera": json.RawMessage(`{}`)}})
	if err != nil {
		t.Fatal(err)
	}
	bootstrap := httptest.NewRecorder()
	server.Handler().ServeHTTP(bootstrap, httptest.NewRequest(http.MethodGet, address, nil))
	if bootstrap.Code != 200 || !strings.Contains(bootstrap.Header().Get("Content-Security-Policy"), "frame-ancestors https://console.example") {
		t.Fatalf("bootstrap: %d %v", bootstrap.Code, bootstrap.Header())
	}
	if strings.Contains(bootstrap.Body.String(), `inner.setAttribute("sandbox", "allow-scripts allow-same-origin`) || strings.Contains(bootstrap.Body.String(), "srcdoc") {
		t.Fatal("View lost opaque isolation")
	}
	if !strings.Contains(bootstrap.Body.String(), `event.origin === "null"`) || !strings.Contains(bootstrap.Body.String(), "event.origin === hostOrigin") {
		t.Fatal("message origin/source guard missing")
	}
	policy, ok := server.readPolicy(httptest.NewRequest(http.MethodGet, address, nil))
	if !ok || len(policy.Permissions) != 0 {
		t.Fatal("advertised unavailable browser permission")
	}
	viewURL, _ := url.Parse(address)
	viewURL.Path = ViewPath
	html := `<!doctype html><html><body><script>fetch("https://undeclared.example")</script></body></html>`
	request := httptest.NewRequest(http.MethodPost, viewURL.String(), strings.NewReader(url.Values{"html": {html}}.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Origin", "https://sandbox.example")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != 200 || response.Body.String() != html {
		t.Fatalf("View=%d %s", response.Code, response.Body.String())
	}
	csp := response.Header().Get("Content-Security-Policy")
	for _, directive := range []string{"connect-src https://api.example", "frame-src 'none'", "object-src 'none'", "form-action 'none'", "frame-ancestors https://sandbox.example https://console.example"} {
		if !strings.Contains(csp, directive) {
			t.Fatalf("missing %s: %s", directive, csp)
		}
	}
	request = httptest.NewRequest(http.MethodPost, viewURL.String(), strings.NewReader(url.Values{"html": {html}}.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Origin", "null")
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	request.Header.Set("Sec-Fetch-Mode", "navigate")
	request.Header.Set("Sec-Fetch-Dest", "iframe")
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("opaque iframe navigation=%d", response.Code)
	}
}

func TestSandboxRejectsPolicyTamperingAndForeignSubmissions(t *testing.T) {
	server := newSandbox(t, Options{PublicBaseURL: "https://sandbox.example"})
	address, err := server.IssueURL(Policy{HostOrigin: "https://console.example"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, method, path, origin string
		status                     int
	}{
		{"foreign form", http.MethodPost, ViewPath, "https://attacker.example", 403},
		{"missing origin", http.MethodPost, ViewPath, "", 403},
		{"unbound null origin", http.MethodPost, ViewPath, "null", 403},
		{"no management API", http.MethodGet, "/api/servers", "", 404},
		{"no Console assets", http.MethodGet, "/assets/index.js", "", 404},
		{"no signer", http.MethodPost, "/api/mcp-apps/sandbox", "https://sandbox.example", 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, _ := url.Parse(address)
			u.Path = tc.path
			r := httptest.NewRequest(tc.method, u.String(), strings.NewReader("html=test"))
			r.Header.Set("Origin", tc.origin)
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w := httptest.NewRecorder()
			server.Handler().ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("status=%d", w.Code)
			}
		})
	}
	u, _ := url.Parse(address)
	query := u.Query()
	query.Set("token", query.Get("token")+"A")
	u.RawQuery = query.Encode()
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, u.String(), nil))
	if w.Code != 403 {
		t.Fatal("tampered policy accepted")
	}
}
