package routing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mcp-platform/gateway/internal/httpclient"
)

const downloadTTLSeconds = 10 * 60

// DownloadProxy handles signed download requests.
type DownloadProxy struct {
	keys          []string
	client        *http.Client
	headerTimeout time.Duration
}

// NewDownloadProxy creates a download proxy with the given signing keys.
func NewDownloadProxy(keys []string) *DownloadProxy {
	return &DownloadProxy{keys: slices.Clone(keys), client: httpclient.NewSameOrigin(), headerTimeout: 30 * time.Second}
}

// Enabled reports whether any signing key is configured.
func (p *DownloadProxy) Enabled() bool {
	return len(p.keys) > 0
}

// ServeDownload handles a signed download request.
func (p *DownloadProxy) ServeDownload(w http.ResponseWriter, r *http.Request, serverID string,
	getOrigin func(serverID string) (string, map[string]string, error)) {
	if len(p.keys) == 0 {
		http.Error(w, `{"error":"Gateway download proxy is not configured"}`, http.StatusServiceUnavailable)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	encodedTarget := r.URL.Query().Get("target")
	expires := r.URL.Query().Get("expires")
	supplied := r.URL.Query().Get("signature")

	targetBytes, err := base64.RawURLEncoding.DecodeString(encodedTarget)
	if err != nil {
		http.Error(w, `{"error":"Invalid or expired download link"}`, http.StatusForbidden)
		return
	}
	target := string(targetBytes)

	expiry, err := strconv.ParseInt(expires, 10, 64)
	if err != nil || expiry < time.Now().Unix() {
		http.Error(w, `{"error":"Invalid or expired download link"}`, http.StatusForbidden)
		return
	}

	// Verify signature.
	valid := false
	for _, key := range p.keys {
		if hmac.Equal([]byte(supplied), []byte(downloadSignature(key, serverID, target, expires))) {
			valid = true
			break
		}
	}
	if !valid {
		http.Error(w, `{"error":"Invalid or expired download link"}`, http.StatusForbidden)
		return
	}

	if !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") {
		http.Error(w, `{"error":"Invalid download target"}`, http.StatusForbidden)
		return
	}

	origin, headers, err := getOrigin(serverID)
	if err != nil || origin == "" {
		http.Error(w, `{"error":"MCP server is unavailable"}`, http.StatusNotFound)
		return
	}

	destURL, err := url.Parse(origin)
	if err != nil {
		http.Error(w, `{"error":"Invalid origin"}`, http.StatusInternalServerError)
		return
	}
	targetURL, err := url.ParseRequestURI(target)
	if err != nil || targetURL.IsAbs() || targetURL.Host != "" || strings.HasPrefix(targetURL.Path, "//") {
		http.Error(w, `{"error":"Invalid download target"}`, http.StatusForbidden)
		return
	}
	destURL.Path = targetURL.Path
	destURL.RawPath = targetURL.RawPath
	destURL.RawQuery = targetURL.RawQuery
	destURL.ForceQuery = targetURL.ForceQuery
	destURL.Fragment = ""
	destURL.RawFragment = ""

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	upstreamReq, err := http.NewRequestWithContext(ctx, r.Method, destURL.String(), nil)
	if err != nil {
		http.Error(w, `{"error":"Internal error"}`, http.StatusInternalServerError)
		return
	}
	for k, v := range headers {
		upstreamReq.Header.Set(k, v)
	}
	for _, name := range []string{"Accept", "Range", "If-Range", "If-Match", "If-None-Match", "If-Modified-Since", "If-Unmodified-Since"} {
		if v := r.Header.Get(name); v != "" {
			upstreamReq.Header.Set(name, v)
		}
	}
	upstreamReq.Header.Set("Accept-Encoding", "identity")

	// Bound the wait for headers without imposing a total duration on large
	// file streams. The parent request still owns streaming cancellation.
	watchdog := time.AfterFunc(p.headerTimeout, cancel)
	defer watchdog.Stop()
	proxy := httputil.ReverseProxy{
		Rewrite: func(request *httputil.ProxyRequest) {
			// Only the configured credentials and explicit download headers cross
			// this boundary; incoming bearer tokens and cookies are not forwarded.
			request.Out = upstreamReq.WithContext(request.Out.Context())
		},
		Transport: downloadRoundTrip(func(request *http.Request) (*http.Response, error) {
			response, err := p.client.Do(request)
			watchdog.Stop()
			return response, err
		}),
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, `{"error":"Upstream fetch failed"}`, http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, r.WithContext(ctx))
}

type downloadRoundTrip func(*http.Request) (*http.Response, error)

func (roundTrip downloadRoundTrip) RoundTrip(request *http.Request) (*http.Response, error) {
	return roundTrip(request)
}

func downloadSignature(secret, serverID, target, expires string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(serverID))
	mac.Write([]byte("\n"))
	mac.Write([]byte(target))
	mac.Write([]byte("\n"))
	mac.Write([]byte(expires))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
