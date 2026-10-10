package routing

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const downloadTTLSeconds = 10 * 60

// DownloadProxy handles signed download requests.
type DownloadProxy struct {
	keys []string
}

// NewDownloadProxy creates a download proxy with the given signing keys.
func NewDownloadProxy(keys []string) *DownloadProxy {
	return &DownloadProxy{keys: keys}
}

// Enabled reports whether any signing key is configured.
func (p *DownloadProxy) Enabled() bool {
	return len(p.keys) > 0
}

// ExternalizeLinks rewrites same-origin HTTP file links in a tool result so they
// go through the Gateway's signed download proxy.
//
// `origin` is the server's *service-level* URL rather than a pod URL: a file link
// must stay valid after the replica that produced it goes away, and the Service
// still load-balances the fetch. A link whose origin does not match is left
// untouched — signing an arbitrary external URL would turn the data plane into a
// proxy for whatever a downstream server named, which is both an SSRF vector and
// a way to launder traffic through the platform's credential.
//
// Two shapes are rewritten, matching externalizeDownloadLinks in
// the removed apps/gateway/src/download-proxy.ts: `content[]` blocks of type resource_link,
// and any `download_url` / `downloadUrl` string anywhere inside
// `structuredContent`.
func (p *DownloadProxy) ExternalizeLinks(result map[string]any, serverID, origin, requestURL string) map[string]any {
	if len(p.keys) == 0 || result == nil || strings.TrimSpace(origin) == "" {
		return result
	}
	signingKey := p.keys[0]
	rewrite := func(uri string) string { return p.proxiedURL(uri, serverID, origin, requestURL, signingKey) }

	changed := false
	cloned := make(map[string]any, len(result))
	for k, v := range result {
		cloned[k] = v
	}

	if content, ok := cloned["content"].([]any); ok {
		newContent := make([]any, len(content))
		for i, item := range content {
			block, ok := item.(map[string]any)
			if !ok || block["type"] != "resource_link" {
				newContent[i] = item
				continue
			}
			uri, ok := block["uri"].(string)
			if !ok || uri == "" {
				newContent[i] = item
				continue
			}
			rewritten := rewrite(uri)
			if rewritten == uri {
				newContent[i] = item
				continue
			}
			changed = true
			newBlock := make(map[string]any, len(block))
			for k, v := range block {
				newBlock[k] = v
			}
			newBlock["uri"] = rewritten
			newContent[i] = newBlock
		}
		cloned["content"] = newContent
	}

	if structured, present := cloned["structuredContent"]; present {
		rewritten, structuredChanged := rewriteStructuredDownloads(structured, rewrite)
		if structuredChanged {
			cloned["structuredContent"] = rewritten
			changed = true
		}
	}

	if changed {
		return cloned
	}
	return result
}

// rewriteStructuredDownloads rewrites `download_url` / `downloadUrl` strings at
// any depth, leaving every other field untouched, and reports whether anything
// actually changed.
//
// The flag replaces comparing serialised values afterwards: that reserialised the
// whole payload on every `tools/call` and answered a different question (whether
// two values look alike) than the caller asks (whether this rewrite did
// anything). An untouched value is returned as it stands, so no copy is
// allocated for the common case.
func rewriteStructuredDownloads(value any, rewrite func(string) string) (any, bool) {
	switch typed := value.(type) {
	case []any:
		items := make([]any, len(typed))
		changed := false
		for i, item := range typed {
			rewritten, itemChanged := rewriteStructuredDownloads(item, rewrite)
			changed = changed || itemChanged
			items[i] = rewritten
		}
		if !changed {
			return value, false
		}
		return items, true
	case map[string]any:
		result := make(map[string]any, len(typed))
		changed := false
		for key, item := range typed {
			if key == "download_url" || key == "downloadUrl" {
				if uri, ok := item.(string); ok {
					rewritten := rewrite(uri)
					result[key] = rewritten
					changed = changed || rewritten != uri
					continue
				}
			}
			rewritten, itemChanged := rewriteStructuredDownloads(item, rewrite)
			changed = changed || itemChanged
			result[key] = rewritten
		}
		if !changed {
			return value, false
		}
		return result, true
	default:
		return value, false
	}
}

// proxiedURL builds the signed capability URL for one download target, or
// returns the URI unchanged when it does not address the owning server.
func (p *DownloadProxy) proxiedURL(uri, serverID, origin, requestURL, secret string) string {
	source, err := url.Parse(uri)
	if err != nil || (source.Scheme != "http" && source.Scheme != "https") {
		return uri
	}
	endpoint, err := url.Parse(origin)
	if err != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return uri
	}
	// Same origin only: the proxy fetches the target on the Gateway's behalf.
	if source.Host != endpoint.Host || !strings.EqualFold(source.Scheme, endpoint.Scheme) {
		return uri
	}
	target := source.Path
	if source.RawQuery != "" {
		target += "?" + source.RawQuery
	}
	expires := strconv.FormatInt(time.Now().Unix()+downloadTTLSeconds, 10)
	sig := downloadSignature(secret, serverID, target, expires)

	dest, err := url.Parse(requestURL)
	if err != nil {
		return uri
	}
	dest.Path = fmt.Sprintf("/mcp/%s/_download", url.PathEscape(serverID))
	q := dest.Query()
	q.Set("target", base64.RawURLEncoding.EncodeToString([]byte(target)))
	q.Set("expires", expires)
	q.Set("signature", sig)
	dest.RawQuery = q.Encode()
	return dest.String()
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

	upstreamReq, err := http.NewRequestWithContext(r.Context(), r.Method, destURL.String(), nil)
	if err != nil {
		http.Error(w, `{"error":"Internal error"}`, http.StatusInternalServerError)
		return
	}
	for k, v := range headers {
		upstreamReq.Header.Set(k, v)
	}
	for _, name := range []string{"Accept", "Range", "If-Match", "If-None-Match", "If-Modified-Since"} {
		if v := r.Header.Get(name); v != "" {
			upstreamReq.Header.Set(name, v)
		}
	}
	upstreamReq.Header.Set("Accept-Encoding", "identity")

	// Keep every fetch on the configured service origin. net/http forwards
	// custom headers (including X-API-Key) across redirects by default, so a
	// downstream 302 must not make the Gateway send its credential elsewhere.
	client := *http.DefaultClient
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) >= 10 || !strings.EqualFold(next.URL.Scheme, destURL.Scheme) || !strings.EqualFold(next.URL.Host, destURL.Host) {
			return fmt.Errorf("download redirect leaves the configured service origin")
		}
		return nil
	}
	resp, err := client.Do(upstreamReq)
	if err != nil {
		http.Error(w, `{"error":"Upstream fetch failed"}`, http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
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
