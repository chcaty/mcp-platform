package config

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

// OAuth discovery is explicitly configured: request Host/forwarded headers
// must never decide the resource identifier or authorization server.
func (c *Config) validateOAuth() error {
	if c.OAuthResourceURL == "" {
		if len(c.OAuthScopes) != 0 {
			return fmt.Errorf("GATEWAY_OAUTH_SCOPES requires GATEWAY_OAUTH_RESOURCE_URL")
		}
		return nil
	}
	if c.AuthMode != "keycloak" && c.AuthMode != "" || c.DevAuth || c.KeycloakAudience == "" {
		return fmt.Errorf("MCP OAuth requires verified keycloak mode and KEYCLOAK_AUDIENCE")
	}
	for _, raw := range []string{c.OAuthResourceURL, c.KeycloakIssuer} {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
			return fmt.Errorf("invalid MCP OAuth URL")
		}
		ip := net.ParseIP(parsed.Hostname())
		local := parsed.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
		if parsed.Scheme != "https" && !(parsed.Scheme == "http" && local && !c.Production) {
			return fmt.Errorf("MCP OAuth URLs require HTTPS (local development excepted)")
		}
	}
	for _, scope := range c.OAuthScopes {
		if strings.TrimSpace(scope) != scope || scope == "" {
			return fmt.Errorf("invalid MCP OAuth scope")
		}
		for _, ch := range scope {
			if ch < 0x21 || ch > 0x7e || ch == '"' || ch == '\\' {
				return fmt.Errorf("invalid MCP OAuth scope")
			}
		}
	}
	return nil
}

func (c *Config) OAuthMetadataURL() string {
	parsed, err := url.Parse(c.OAuthResourceURL)
	if err != nil || parsed.Host == "" {
		return ""
	}
	parsed.Path = "/.well-known/oauth-protected-resource" + strings.TrimRight(parsed.Path, "/")
	parsed.RawPath = ""
	return parsed.String()
}
