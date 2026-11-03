package sandbox

import (
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

//go:embed proxy.html
var proxyHTML []byte

const (
	ProxyPath = "/mcp/_apps/sandbox"
	ViewPath  = "/mcp/_apps/view"
)

// Options reuses the existing Gateway origin and download keyring.
type Options struct {
	Keys          []string
	PublicBaseURL string
}

type Server struct {
	options Options
	keys    [][]byte
}

func New(options Options) (*Server, error) {
	if options.PublicBaseURL != "" {
		if _, err := parseOrigin(options.PublicBaseURL); err != nil {
			return nil, fmt.Errorf("GATEWAY_PUBLIC_BASE_URL: %w", err)
		}
	}
	server := &Server{options: options}
	for _, secret := range options.Keys {
		if secret == "" {
			continue
		}
		// Domain separation prevents download signatures authorizing HTML.
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte("mcp-platform/mcp-app-sandbox-policy/v1"))
		server.keys = append(server.keys, mac.Sum(nil))
	}
	if len(server.keys) == 0 {
		return nil, errors.New("MCP App sandbox requires GATEWAY_DOWNLOAD_SECRET")
	}
	return server, nil
}

// Handler serves only bootstrap and signed HTML documents. No API or assets
// from the management origin are exposed, even if their paths are requested.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), clipboard-write=()")
		policy, ok := s.readPolicy(r)
		if !ok {
			http.Error(w, "Invalid or expired sandbox configuration", http.StatusForbidden)
			return
		}
		if r.URL.Path == ProxyPath && r.Method == http.MethodGet {
			// The proxy can only submit a signed View to its own isolated origin.
			w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; frame-src 'self'; form-action 'self'; base-uri 'none'; object-src 'none'; frame-ancestors "+policy.HostOrigin)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(proxyHTML)
			return
		}
		if r.URL.Path != ViewPath || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if !s.sameOrigin(r) {
			http.Error(w, "Invalid sandbox submission origin", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid or oversized HTML resource", http.StatusBadRequest)
			return
		}
		html := r.PostForm.Get("html")
		if strings.TrimSpace(html) == "" {
			http.Error(w, "HTML resource is empty", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Security-Policy", policy.contentSecurityPolicy(s.origin(r)))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(html))
	})
}

func (s *Server) sameOrigin(r *http.Request) bool {
	// Chromium serializes the Origin as null when the signed HTML form targets
	// an opaque iframe. Fetch Metadata still identifies the same-origin proxy
	// navigation. The HMAC binds its immutable policy and frame-ancestors binds
	// both ancestors; an arbitrary null-origin fetch is never accepted.
	if r.Header.Get("Origin") == "null" {
		return r.Header.Get("Sec-Fetch-Site") == "same-origin" && r.Header.Get("Sec-Fetch-Mode") == "navigate" && r.Header.Get("Sec-Fetch-Dest") == "iframe"
	}
	origin, err := parseOrigin(r.Header.Get("Origin"))
	if err != nil {
		return false
	}
	return origin.String() == s.origin(r)
}

func (s *Server) origin(r *http.Request) string {
	if s.options.PublicBaseURL != "" {
		public, _ := parseOrigin(s.options.PublicBaseURL)
		return public.String()
	}
	u, err := parseOrigin("http://" + r.Host)
	if err != nil {
		return ""
	}
	return u.String()
}
