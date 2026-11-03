// Package sandbox serves MCP Apps on the existing Gateway's browser origin.
package sandbox

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// Policy contains the resource declarations the Console approved for one View.
type Policy struct {
	HostOrigin  string                     `json:"hostOrigin"`
	CSP         map[string][]string        `json:"csp,omitempty"`
	Permissions map[string]json.RawMessage `json:"permissions,omitempty"`
}

func (p Policy) validate() error {
	if _, err := parseOrigin(p.HostOrigin); err != nil {
		return fmt.Errorf("invalid Console origin: %w", err)
	}
	for name, sources := range p.CSP {
		switch name {
		case "connectDomains", "resourceDomains", "frameDomains", "baseUriDomains":
		default:
			continue // Unknown metadata stays forward compatible.
		}
		for _, source := range sources {
			if !validSource(source, name == "connectDomains") {
				return fmt.Errorf("unsupported CSP origin in %s", name)
			}
		}
	}
	for name, value := range p.Permissions {
		switch name {
		case "camera", "microphone", "geolocation", "clipboardWrite":
			var object map[string]any
			if json.Unmarshal(value, &object) != nil || object == nil {
				return fmt.Errorf("invalid permission %s", name)
			}
		}
	}
	return nil
}

func parseOrigin(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" || strings.ContainsAny(raw, "\r\n\t ;") {
		return nil, fmt.Errorf("expected HTTP(S) origin")
	}
	u.Path = ""
	return u, nil
}

func validSource(raw string, websocket bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u == nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || strings.ContainsAny(raw, "\r\n\t ;") {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" && !(websocket && (u.Scheme == "ws" || u.Scheme == "wss")) {
		return false
	}
	host := strings.TrimPrefix(u.Hostname(), "*.")
	if net.ParseIP(host) != nil {
		return true
	}
	if host == "" || strings.Contains(host, "*") {
		return false
	}
	for _, c := range host {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-') {
			return false
		}
	}
	return true
}

func (p Policy) contentSecurityPolicy(sandboxOrigin string) string {
	sources := func(name string) string {
		if len(p.CSP[name]) == 0 {
			return "'none'"
		}
		return strings.Join(p.CSP[name], " ")
	}
	resources := strings.Join(p.CSP["resourceDomains"], " ")
	base := sources("baseUriDomains")
	if len(p.CSP["baseUriDomains"]) == 0 {
		base = "'self'"
	}
	return strings.Join([]string{
		"default-src 'none'",
		"script-src 'unsafe-inline' " + resources,
		"style-src 'unsafe-inline' " + resources,
		"img-src data: blob: " + resources,
		"font-src data: " + resources,
		"media-src data: blob: " + resources,
		"connect-src " + sources("connectDomains"),
		"frame-src " + sources("frameDomains"),
		"base-uri " + base,
		"object-src 'none'",
		"form-action 'none'",
		"frame-ancestors " + sandboxOrigin + " " + p.HostOrigin,
	}, "; ")
}
