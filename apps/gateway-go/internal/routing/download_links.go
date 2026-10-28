package routing

import (
	"encoding/base64"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ExternalizeLinks signs only links on the owning service origin. JSON branches
// are copied on their first change; ordinary tool results keep their original
// maps and slices without allocating a duplicate structured-content tree.
func (p *DownloadProxy) ExternalizeLinks(result map[string]any, serverID, origin, requestURL string) map[string]any {
	if len(p.keys) == 0 || result == nil || strings.TrimSpace(origin) == "" {
		return result
	}
	rewrite := func(uri string) string { return p.proxiedURL(uri, serverID, origin, requestURL, p.keys[0]) }
	var cloned map[string]any
	replace := func(key string, value any) {
		if cloned == nil {
			cloned = maps.Clone(result)
		}
		cloned[key] = value
	}
	if content, ok := result["content"].([]any); ok {
		var rewrittenContent []any
		for index, item := range content {
			block, ok := item.(map[string]any)
			if !ok || block["type"] != "resource_link" {
				continue
			}
			uri, ok := block["uri"].(string)
			if !ok || uri == "" {
				continue
			}
			rewritten := rewrite(uri)
			if rewritten == uri {
				continue
			}
			if rewrittenContent == nil {
				rewrittenContent = slices.Clone(content)
			}
			rewrittenBlock := maps.Clone(block)
			rewrittenBlock["uri"] = rewritten
			rewrittenContent[index] = rewrittenBlock
		}
		if rewrittenContent != nil {
			replace("content", rewrittenContent)
		}
	}
	if structured, ok := result["structuredContent"]; ok {
		if rewritten, changed := rewriteStructuredDownloads(structured, rewrite); changed {
			replace("structuredContent", rewritten)
		}
	}
	if cloned == nil {
		return result
	}
	return cloned
}

func rewriteStructuredDownloads(value any, rewrite func(string) string) (any, bool) {
	switch typed := value.(type) {
	case []any:
		var cloned []any
		for index, item := range typed {
			if rewritten, changed := rewriteStructuredDownloads(item, rewrite); changed {
				if cloned == nil {
					cloned = slices.Clone(typed)
				}
				cloned[index] = rewritten
			}
		}
		if cloned != nil {
			return cloned, true
		}
	case map[string]any:
		var cloned map[string]any
		for key, item := range typed {
			rewritten, changed := item, false
			if uri, ok := item.(string); ok && (key == "download_url" || key == "downloadUrl") {
				next := rewrite(uri)
				rewritten, changed = next, next != uri
			} else {
				rewritten, changed = rewriteStructuredDownloads(item, rewrite)
			}
			if changed {
				if cloned == nil {
					cloned = maps.Clone(typed)
				}
				cloned[key] = rewritten
			}
		}
		if cloned != nil {
			return cloned, true
		}
	}
	return value, false
}

func (p *DownloadProxy) proxiedURL(uri, serverID, origin, requestURL, secret string) string {
	source, err := url.Parse(uri)
	if err != nil || (source.Scheme != "http" && source.Scheme != "https") {
		return uri
	}
	endpoint, err := url.Parse(origin)
	if err != nil || endpoint.Host == "" || !strings.EqualFold(source.Scheme, endpoint.Scheme) || !strings.EqualFold(source.Host, endpoint.Host) {
		return uri
	}
	target := source.EscapedPath()
	if target == "" {
		target = "/"
	}
	if source.RawQuery != "" || source.ForceQuery {
		target += "?" + source.RawQuery
	}
	expires := strconv.FormatInt(time.Now().Unix()+downloadTTLSeconds, 10)
	signature := downloadSignature(secret, serverID, target, expires)
	dest, err := url.Parse(requestURL)
	if err != nil || (dest.Scheme != "http" && dest.Scheme != "https") || dest.Host == "" {
		return uri
	}
	dest.Path = "/mcp/" + serverID + "/_download"
	dest.RawPath = "/mcp/" + url.PathEscape(serverID) + "/_download"
	dest.Fragment, dest.RawFragment = "", ""
	dest.User = nil
	dest.ForceQuery = false
	query := url.Values{}
	query.Set("target", base64.RawURLEncoding.EncodeToString([]byte(target)))
	query.Set("expires", expires)
	query.Set("signature", signature)
	dest.RawQuery = query.Encode()
	return dest.String()
}
