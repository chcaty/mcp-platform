package gateway

import (
	"net/http"
	"strings"

	"github.com/mcp-platform/gateway/internal/registry"
)

// externalizeDownloads replaces same-origin file links with signed Gateway
// download URLs, so a client can fetch a generated file without reaching the
// downstream MCP at all.
//
// The rewrite is applied to the *response* only: the returned result is what the
// caller sees, while the links before the rewrite are what got learned above, so
// a later `resources/read` still addresses the downstream.
func (h *Handler) externalizeDownloads(r *http.Request, entry *registry.ServerSnapshot, result any) any {
	object, ok := result.(map[string]any)
	if !ok {
		return result
	}
	publicBaseURL := h.publicBaseURL
	if publicBaseURL == "" {
		publicBaseURL = requestBaseURL(r)
	}
	if publicBaseURL == "" {
		return result
	}
	if h.downloads == nil {
		return result
	}
	return h.downloads.ExternalizeLinks(object, entry.ID, entry.DownloadOrigin(), publicBaseURL+"/mcp")
}

// requestBaseURL reconstructs the caller-visible origin the way the Node Gateway
// does: the forwarded scheme and host first, then the request's own.
func requestBaseURL(r *http.Request) string {
	if r == nil {
		return ""
	}
	scheme := "http"
	if forwarded := r.Header.Get("X-Forwarded-Proto"); forwarded != "" {
		scheme = strings.ToLower(strings.TrimSpace(strings.Split(forwarded, ",")[0]))
	} else if r.TLS != nil {
		scheme = "https"
	}
	host := r.Host
	if forwarded := r.Header.Get("X-Forwarded-Host"); forwarded != "" {
		host = strings.TrimSpace(strings.Split(forwarded, ",")[0])
	}
	if host == "" {
		return ""
	}
	return scheme + "://" + host
}
