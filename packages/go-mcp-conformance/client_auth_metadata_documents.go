package mcpconformance

import "strings"

func authorizationServerMetadata(config authMetadataConfig, authURL, issuer, endpointPrefix string) map[string]any {
	authMethods := []string{"none"}
	if config.tokenAuthMethod != "" {
		authMethods = []string{config.tokenAuthMethod}
	}
	if config.preRegistered {
		authMethods = []string{"client_secret_basic"}
	}
	result := map[string]any{
		"issuer": issuer, "authorization_endpoint": authURL + endpointPrefix + "/authorize", "token_endpoint": authURL + endpointPrefix + "/token",
		"response_types_supported":         []string{"code"},
		"grant_types_supported":            []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported": []string{"S256"}, "authorization_response_iss_parameter_supported": true,
		"token_endpoint_auth_methods_supported": authMethods,
	}
	if !config.preRegistered {
		result["registration_endpoint"] = authURL + endpointPrefix + "/register"
	}
	if config.issMode == "not-advertised" || config.issMode == "unexpected" {
		delete(result, "authorization_response_iss_parameter_supported")
	}
	if strings.Contains(config.metadataPath, "openid-configuration") {
		result["jwks_uri"] = authURL + "/.well-known/jwks.json"
		result["subject_types_supported"] = []string{"public"}
		result["id_token_signing_alg_values_supported"] = []string{"RS256"}
	}
	if config.cimd {
		result["client_id_metadata_document_supported"] = true
	}
	if config.dpopMode != "" {
		result["dpop_signing_alg_values_supported"] = []string{"ES256"}
	}
	if config.offlineAccess == "supported" {
		result["scopes_supported"] = []string{"mcp:basic", "offline_access"}
		result["client_id_metadata_document_supported"] = true
	} else if config.offlineAccess == "unsupported" {
		result["scopes_supported"] = []string{"mcp:basic", "mcp:read"}
	}
	return result
}

func protectedResourceMetadata(config authMetadataConfig, protectedURL, authURL string) (map[string]any, string) {
	resource := protectedURL + "/mcp"
	if config.prmPath == "/.well-known/oauth-protected-resource" {
		resource = protectedURL
	}
	if config.resourceMismatch {
		resource = "https://evil.example.com/mcp"
	}
	prm := map[string]any{"resource": resource, "authorization_servers": []string{authURL + config.routePrefix}}
	if config.scopeMode == "prm" {
		prm["scopes_supported"] = []string{"mcp:basic", "mcp:read", "mcp:write"}
	}
	if config.stepUp {
		prm["scopes_supported"] = []string{"mcp:profile"}
	}
	if config.retryLimit {
		prm["scopes_supported"] = []string{"mcp:admin"}
	}
	if config.offlineAccess == "supported" {
		prm["scopes_supported"] = []string{"mcp:basic"}
	} else if config.offlineAccess == "unsupported" {
		prm["scopes_supported"] = []string{"mcp:basic", "mcp:read"}
	}
	return prm, resource
}
