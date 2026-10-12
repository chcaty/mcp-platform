package server

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
)

// webAppFS holds the Console bundle embedded into the Manager binary. The
// placeholder shell in webapp/index.html is what a Manager built without a
// Console bundle serves; a real build replaces the directory contents.
//
// Serving that placeholder instead of a 404 is a deliberate divergence from the
// Node.js Manager, which answers 404 for every asset when `CONSOLE_DIST_DIR` is
// unset. The target architecture embeds the Console in the Manager binary, so a
// binary always has *something* to serve and `GET /` answering 200 is the honest
// description of this build; a build that embeds the real bundle behaves
// identically either way. The trade-off is recorded in docs/archive/go-rewrite-roadmap.md
// and README.md ("Go 版服务").
//
//go:embed all:webapp
var webAppFS embed.FS

// WebAppOptions configures static asset serving.
type WebAppOptions struct {
	// Root, when non-empty, serves the Console bundle from this directory on
	// disk instead of the embedded copy (development).
	Root string
	// ExemptPrefixes are path prefixes the SPA fallback must never swallow.
	// Defaults to /api, /internal, /health, /mcp.
	ExemptPrefixes []string
}

// reservedPrefixes are the paths owned by other endpoints. The SPA fallback must
// never shadow them, and /mcp in particular stays a Gateway route: the Manager
// does not serve MCP.
var reservedPrefixes = []string{"/api", "/internal", "/health", "/mcp"}

// contentTypes maps a file extension to the Content-Type the Node.js Manager
// sent for it (the removed apps/manager/src/static-assets.ts).
var contentTypes = map[string]string{
	".html":        "text/html; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".mjs":         "text/javascript; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".json":        "application/json; charset=utf-8",
	".map":         "application/json; charset=utf-8",
	".svg":         "image/svg+xml",
	".png":         "image/png",
	".jpg":         "image/jpeg",
	".jpeg":        "image/jpeg",
	".gif":         "image/gif",
	".webp":        "image/webp",
	".ico":         "image/x-icon",
	".woff":        "font/woff",
	".woff2":       "font/woff2",
	".txt":         "text/plain; charset=utf-8",
	".webmanifest": "application/manifest+json",
}

// ServeWebApp serves the management UI from the same origin as the management
// API. It reports whether it handled the request; when it returns false the
// caller must continue routing.
//
// A path that matches an exempt prefix, or a non-GET/HEAD method, is never
// handled and nothing is written to w, because the endpoint that owns the path
// must answer it (a request that no handler owns ends as the caller's 404). A
// path that names a real file is served from the embedded bundle, or from
// options.Root when it is set; any other extensionless path is client-side
// routing and renders the SPA shell with status 200.
func ServeWebApp(w http.ResponseWriter, r *http.Request, options WebAppOptions) (bool, error) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false, nil
	}

	pathname := r.URL.EscapedPath()
	if pathname == "" {
		pathname = r.URL.Path
	}
	if pathname == "" {
		pathname = "/"
	}
	if isExemptPath(pathname, options.ExemptPrefixes) {
		return false, nil
	}

	decoded, err := url.PathUnescape(pathname)
	if err != nil {
		return false, nil
	}
	// A NUL or a backslash cannot appear in a valid asset path; treating them as
	// "not ours" keeps Windows-style traversal out of the disk-backed mode.
	if strings.ContainsAny(decoded, "\x00\\") {
		return false, nil
	}

	bundle, err := webAppBundle(options.Root)
	if err != nil {
		return false, err
	}

	if name := assetName(decoded); name != "" {
		data, found, err := readAsset(bundle, name)
		if err != nil {
			return false, err
		}
		if found {
			writeAsset(w, r, decoded, data, contentTypeFor(name))
			return true, nil
		}
	}

	// Client-side routing: extensionless navigation paths render the app shell.
	if path.Ext(decoded) != "" {
		return false, nil
	}
	shell, found, err := readAsset(bundle, "index.html")
	if err != nil {
		return false, err
	}
	if !found {
		return false, nil
	}
	writeAsset(w, r, "/index.html", shell, contentTypes[".html"])
	return true, nil
}

// isExemptPath reports whether pathname belongs to another endpoint.
func isExemptPath(pathname string, prefixes []string) bool {
	if len(prefixes) == 0 {
		prefixes = reservedPrefixes
	}
	for _, prefix := range prefixes {
		if prefix == "" {
			continue
		}
		if pathname == prefix || strings.HasPrefix(pathname, prefix+"/") {
			return true
		}
	}
	return false
}

// webAppBundle returns the filesystem the Console bundle is served from: the
// configured directory in development, the embedded copy otherwise.
func webAppBundle(root string) (fs.FS, error) {
	if strings.TrimSpace(root) == "" {
		bundle, err := fs.Sub(webAppFS, "webapp")
		if err != nil {
			return nil, fmt.Errorf("embedded console bundle: %w", err)
		}
		return bundle, nil
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("console bundle directory %s: %w", root, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("console bundle directory %s: not a directory", root)
	}
	return os.DirFS(root), nil
}

// assetName converts a URL path into a bundle-relative slash path, or "" when
// the path names the bundle root rather than a file.
func assetName(pathname string) string {
	cleaned := path.Clean("/" + pathname)
	relative := strings.TrimPrefix(cleaned, "/")
	if relative == "" || relative == "." || !fs.ValidPath(relative) {
		return ""
	}
	return relative
}

// readAsset reads one file from the bundle. A missing path and a directory are
// both reported as "not found", matching the Node.js stat().isFile() check.
func readAsset(bundle fs.FS, name string) ([]byte, bool, error) {
	info, err := fs.Stat(bundle, name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("stat console asset %s: %w", name, err)
	}
	if info.IsDir() {
		return nil, false, nil
	}
	data, err := fs.ReadFile(bundle, name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read console asset %s: %w", name, err)
	}
	return data, true, nil
}

// writeAsset sends one asset. Content hashed bundles under /assets/ are
// immutable; everything else, the SPA shell in particular, must be revalidated.
func writeAsset(w http.ResponseWriter, r *http.Request, pathname string, data []byte, contentType string) {
	header := w.Header()
	header.Set("Content-Type", contentType)
	header.Set("Content-Length", strconv.Itoa(len(data)))
	header.Set("Cache-Control", cacheControl(pathname))
	header.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

// cacheControl mirrors cacheControl() in static-assets.ts: Vite emits
// content-hashed files under /assets/, so they are immutable.
func cacheControl(pathname string) string {
	if strings.HasPrefix(pathname, "/assets/") {
		return "public, max-age=31536000, immutable"
	}
	return "no-cache"
}

// contentTypeFor resolves an extension to its Content-Type, defaulting to the
// opaque type the Node.js Manager used for unknown extensions.
func contentTypeFor(name string) string {
	if value, ok := contentTypes[strings.ToLower(path.Ext(name))]; ok {
		return value
	}
	return "application/octet-stream"
}
