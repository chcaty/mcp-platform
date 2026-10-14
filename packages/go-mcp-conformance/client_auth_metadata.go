package mcpconformance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

type authMetadataConfig struct {
	prmPath          string
	inChallenge      bool
	metadataPath     string
	routePrefix      string
	trapRoot         bool
	cimd             bool
	scopeMode        string
	tokenAuthMethod  string
	preRegistered    bool
	stepUp           bool
	retryLimit       bool
	resourceMismatch bool
	offlineAccess    string
	issMode          string
	metadataMismatch bool
	dpopMode         string
}

var authMetadataConfigs = map[string]authMetadataConfig{
	"auth/metadata-default":             {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", trapRoot: true},
	"auth/metadata-var1":                {prmPath: "/.well-known/oauth-protected-resource/mcp", metadataPath: "/.well-known/openid-configuration"},
	"auth/metadata-var2":                {prmPath: "/.well-known/oauth-protected-resource", metadataPath: "/.well-known/oauth-authorization-server/tenant1", routePrefix: "/tenant1"},
	"auth/metadata-var3":                {prmPath: "/custom/metadata/location.json", inChallenge: true, metadataPath: "/tenant1/.well-known/openid-configuration", routePrefix: "/tenant1"},
	"auth/basic-cimd":                   {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", cimd: true},
	"auth/scope-from-www-authenticate":  {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", scopeMode: "www"},
	"auth/scope-from-scopes-supported":  {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", scopeMode: "prm"},
	"auth/scope-omitted-when-undefined": {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", scopeMode: "omit"},
	"auth/token-endpoint-auth-basic":    {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", tokenAuthMethod: "client_secret_basic"},
	"auth/token-endpoint-auth-post":     {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", tokenAuthMethod: "client_secret_post"},
	"auth/token-endpoint-auth-none":     {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", tokenAuthMethod: "none"},
	"auth/pre-registration":             {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", preRegistered: true},
	"auth/scope-step-up":                {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", stepUp: true},
	"auth/scope-retry-limit":            {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", retryLimit: true},
	"auth/resource-mismatch":            {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", resourceMismatch: true},
	"auth/offline-access-scope":         {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", offlineAccess: "supported"},
	"auth/offline-access-not-supported": {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", offlineAccess: "unsupported"},
	"auth/iss-supported":                {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", issMode: "supported"},
	"auth/iss-not-advertised":           {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", issMode: "not-advertised"},
	"auth/iss-supported-missing":        {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", issMode: "supported-missing"},
	"auth/iss-wrong-issuer":             {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", issMode: "wrong-issuer"},
	"auth/iss-unexpected":               {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", issMode: "unexpected"},
	"auth/iss-normalized":               {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", issMode: "normalized"},
	"auth/metadata-issuer-mismatch":     {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", metadataMismatch: true},
	"auth/dpop":                         {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", dpopMode: "baseline"},
	"auth/dpop-nonce":                   {prmPath: "/.well-known/oauth-protected-resource/mcp", inChallenge: true, metadataPath: "/.well-known/oauth-authorization-server", dpopMode: "nonce"},
}

// RunClientAuthMetadata runs an OAuth client fixture with separate protected
// resource and authorization servers.
func RunClientAuthMetadata(ctx context.Context, version, scenario string, process ClientProcess) []Check {
	config, ok := authMetadataConfigs[scenario]
	if !ok {
		return []Check{failure("authorization-server-metadata", "AuthorizationServerMetadata", "OAuth metadata discovery", "unknown metadata scenario")}
	}
	if process.Executable == "" {
		return []Check{failure("authorization-server-metadata", "AuthorizationServerMetadata", "OAuth metadata discovery", "client executable is required")}
	}
	return runClientAuthMetadata(ctx, version, config, func(ctx context.Context, endpoint, authURL string) error {
		if config.preRegistered {
			contextData, _ := json.Marshal(map[string]any{"name": scenario, "client_id": "pre-registered-client", "client_secret": "pre-registered-secret", "issuer": authURL})
			process.Environment = append(append([]string{}, process.Environment...), "MCP_CONFORMANCE_CONTEXT="+string(contextData))
		}
		return runClientProcess(ctx, process, scenario, version, endpoint)
	})
}

func runClientAuthMetadata(ctx context.Context, version string, config authMetadataConfig, drive func(context.Context, string, string) error) []Check {
	fixture := newAuthMetadataFixture(version, config)
	defer fixture.close()
	driveErr := drive(ctx, fixture.protected.URL+"/mcp", fixture.auth.URL)
	checks, observed := fixture.snapshot()
	return finalizeAuthMetadataChecks(version, config, checks, observed, fixture.auth.URL, driveErr)
}

func issuerPath(prefix, suffix string) string { return prefix + suffix }

func scopeCheckID(mode string) string {
	switch mode {
	case "www":
		return "scope-from-www-authenticate"
	case "prm":
		return "scope-from-scopes-supported"
	default:
		return "scope-omitted-when-undefined"
	}
}

func issuerCheckID(mode string) string {
	switch mode {
	case "supported", "wrong-issuer":
		return "sep-2468-client-compare-iss-supported"
	case "not-advertised":
		return "sep-2468-client-proceed-no-iss"
	case "supported-missing":
		return "sep-2468-client-reject-missing-iss"
	case "unexpected":
		return "sep-2468-client-compare-iss-unadvertised"
	default:
		return "sep-2468-client-no-normalization"
	}
}

func stringSliceContains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func hasCheckID(checks []Check, id string) bool {
	for _, check := range checks {
		if check.ID == id {
			return true
		}
	}
	return false
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}

func authResourceParameterChecks(authorization, token, prm string) []Check {
	var checks []Check
	authorizationCheck := newCheck("resource-parameter-in-authorization", "ResourceParameterInAuthorization", "Client includes resource in authorization request", nil)
	if authorization == "" {
		authorizationCheck.Status, authorizationCheck.ErrorMessage = "FAILURE", "missing resource"
	}
	checks = append(checks, authorizationCheck)
	tokenCheck := newCheck("resource-parameter-in-token", "ResourceParameterInToken", "Client includes resource in token request", nil)
	if token == "" {
		tokenCheck.Status, tokenCheck.ErrorMessage = "FAILURE", "missing resource"
	}
	checks = append(checks, tokenCheck)
	resource := authorization
	if resource == "" {
		resource = token
	}
	if resource != "" {
		uriCheck := newCheck("resource-parameter-valid-uri", "ResourceParameterValidURI", "Resource is an absolute URI without fragment", nil)
		parsed, err := url.Parse(resource)
		if err != nil || parsed.Scheme == "" || parsed.Fragment != "" {
			uriCheck.Status, uriCheck.ErrorMessage = "FAILURE", "resource is not an absolute URI without fragment"
		}
		checks = append(checks, uriCheck)
	}
	if authorization != "" && token != "" {
		consistent := newCheck("resource-parameter-consistency", "ResourceParameterConsistency", "Authorization and token resource values agree", nil)
		if authorization != token {
			consistent.Status, consistent.ErrorMessage = "FAILURE", "resource parameters differ"
		}
		checks = append(checks, consistent)
	}
	if prm != "" && (authorization != "" || token != "") {
		match := newCheck("resource-parameter-matches-prm", "ResourceParameterMatchesPRM", "Resource equals protected resource metadata identifier", nil)
		if authorization != prm || token != prm {
			match.Status, match.ErrorMessage = "FAILURE", "resource differs from PRM identifier"
		}
		checks = append(checks, match)
	}
	return checks
}
