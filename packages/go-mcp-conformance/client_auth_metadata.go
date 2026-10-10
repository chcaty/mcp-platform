package mcpconformance

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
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

// RunClientAuthMetadata ports the four official OAuth metadata-discovery
// fixtures. Each uses separate protected-resource and authorization servers.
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
	var mu sync.Mutex
	checks := []Check{}
	var authorizationResource, tokenResource, prmResource, codeChallenge string
	var boundToken string
	var dpopTokenObserved, dpopTokenValid, dpopASChallenge, dpopASHonored, dpopRSChallenge, dpopRSHonored bool
	var dpopRSAuthenticated, dpopNonDPoPScheme, dpopReplay bool
	var dpopProofError string
	dpopJTIs := map[string]bool{}
	authAttempts, tokenSerial, authenticatedRequests := 0, 0, 0
	lastAuthScopes := []string{}
	tokenScopes := map[string][]string{}
	grantTypesChecked := false
	var protected, auth *httptest.Server
	add := func(check Check) {
		mu.Lock()
		checks = append(checks, check)
		mu.Unlock()
	}
	auth = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		issuer := auth.URL + config.routePrefix
		endpointPrefix := config.routePrefix
		if config.metadataMismatch {
			issuer = "https://attacker.example.com"
			endpointPrefix = "/mismatched-as"
		}
		switch {
		case request.Method == http.MethodGet && request.URL.Path == config.metadataPath:
			add(newCheck("authorization-server-metadata", "AuthorizationServerMetadata", "Client requested authorization server metadata", nil))
			authMethods := []string{"none"}
			if config.tokenAuthMethod != "" {
				authMethods = []string{config.tokenAuthMethod}
			}
			if config.preRegistered {
				authMethods = []string{"client_secret_basic"}
			}
			result := map[string]any{
				"issuer": issuer, "authorization_endpoint": auth.URL + endpointPrefix + "/authorize", "token_endpoint": auth.URL + endpointPrefix + "/token",
				"response_types_supported":         []string{"code"},
				"grant_types_supported":            []string{"authorization_code", "refresh_token"},
				"code_challenge_methods_supported": []string{"S256"}, "authorization_response_iss_parameter_supported": true,
				"token_endpoint_auth_methods_supported": authMethods,
			}
			if !config.preRegistered {
				result["registration_endpoint"] = auth.URL + endpointPrefix + "/register"
			}
			if config.issMode == "not-advertised" || config.issMode == "unexpected" {
				delete(result, "authorization_response_iss_parameter_supported")
			}
			if strings.Contains(config.metadataPath, "openid-configuration") {
				result["jwks_uri"] = auth.URL + "/.well-known/jwks.json"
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
			writeJSON(writer, http.StatusOK, result)
		case request.Method == http.MethodGet && request.URL.Path == "/.well-known/oauth-authorization-server" && config.routePrefix != "":
			check := newCheck("authorization-server-metadata-wrong-path", "AuthorizationServerMetadataWrongPath", "Client requested AS metadata at root instead of issuer path", nil)
			check.Status = "FAILURE"
			add(check)
			writer.WriteHeader(http.StatusNotFound)
		case request.Method == http.MethodPost && request.URL.Path == issuerPath(endpointPrefix, "/register"):
			if config.preRegistered {
				writer.WriteHeader(http.StatusNotFound)
				return
			}
			var body map[string]any
			_ = json.NewDecoder(request.Body).Decode(&body)
			if config.offlineAccess == "supported" {
				grantTypes, _ := body["grant_types"].([]any)
				hasRefresh := false
				for _, item := range grantTypes {
					if item == "refresh_token" {
						hasRefresh = true
					}
				}
				check := newCheck("sep-2207-client-metadata-grant-types", "ClientMetadataGrantTypes", "Client metadata includes refresh_token", nil)
				if !hasRefresh {
					check.Status, check.ErrorMessage = "WARNING", "registration omitted refresh_token grant"
				}
				check.Details = map[string]any{"registrationMethod": "DCR", "grantTypes": grantTypes}
				add(check)
				mu.Lock()
				grantTypesChecked = true
				mu.Unlock()
			}
			add(newCheck("client-registration", "ClientRegistration", "Client registered with authorization server", nil))
			if version >= "2026-07-28" {
				appType, _ := body["application_type"].(string)
				check := newCheck("sep-837-application-type-present", "DCRApplicationType", "Client specifies native or web application_type", nil)
				if appType != "native" && appType != "web" {
					check.Status, check.ErrorMessage = "FAILURE", "application_type must be native or web"
				}
				add(check)
			}
			registration := map[string]any{"client_id": "test-client-id", "client_name": "test-client", "redirect_uris": body["redirect_uris"]}
			if config.tokenAuthMethod != "none" {
				registration["client_secret"] = "test-client-secret"
			}
			if config.tokenAuthMethod != "" {
				registration["token_endpoint_auth_method"] = config.tokenAuthMethod
			}
			writeJSON(writer, http.StatusCreated, registration)
		case request.Method == http.MethodGet && request.URL.Path == issuerPath(endpointPrefix, "/authorize"):
			add(newCheck("authorization-request", "AuthorizationRequest", "Client made authorization request", nil))
			query := request.URL.Query()
			mu.Lock()
			authorizationResource = query.Get("resource")
			codeChallenge = query.Get("code_challenge")
			challenge := codeChallenge
			authAttempts++
			attempt := authAttempts
			lastAuthScopes = strings.Fields(query.Get("scope"))
			mu.Unlock()
			if config.stepUp {
				id, wanted := "scope-step-up-initial", "mcp:basic"
				if attempt > 1 {
					id, wanted = "scope-step-up-escalation", "mcp:write"
				}
				if attempt <= 2 {
					check := newCheck(id, "ClientScopeStepUp", "Client requests challenged scope", nil)
					if !stringSliceContains(strings.Fields(query.Get("scope")), wanted) {
						check.Status, check.ErrorMessage = "WARNING", "client omitted "+wanted
					}
					add(check)
				}
				if attempt == 2 && version >= "2026-07-28" {
					check := newCheck("sep-2350-scope-union-on-reauth", "ClientScopeUnion", "Client retains previously granted scope", nil)
					if !stringSliceContains(strings.Fields(query.Get("scope")), "mcp:basic") {
						check.Status, check.ErrorMessage = "WARNING", "client dropped previously granted mcp:basic"
					}
					add(check)
				}
			}
			if config.retryLimit {
				check := newCheck("scope-retry-auth-attempt", "AuthorizationAttempt", "Client made authorization request", nil)
				check.Status = "INFO"
				check.Details = map[string]any{"attemptNumber": attempt, "requestedScope": query.Get("scope")}
				add(check)
			}
			if config.offlineAccess != "" {
				requested := stringSliceContains(strings.Fields(query.Get("scope")), "offline_access")
				id := "sep-2207-offline-access-requested"
				check := newCheck(id, "ClientOfflineAccess", "Client handles offline_access scope", nil)
				if config.offlineAccess == "supported" {
					if !requested {
						check.Status, check.ErrorMessage = "INFO", "client chose not to request optional offline_access"
					}
				} else {
					check.ID = "sep-2207-offline-access-not-requested"
					if requested {
						check.Status, check.ErrorMessage = "FAILURE", "client requested unsupported offline_access"
					}
				}
				check.Details = map[string]any{"requestedScope": query.Get("scope")}
				add(check)
			}
			challengeCheck := newCheck("pkce-code-challenge-sent", "PKCECodeChallenge", "Client sends PKCE challenge", nil)
			if challenge == "" {
				challengeCheck.Status, challengeCheck.ErrorMessage = "FAILURE", "missing code_challenge"
			}
			add(challengeCheck)
			methodCheck := newCheck("pkce-s256-method-used", "PKCES256Method", "Client uses PKCE S256", nil)
			if query.Get("code_challenge_method") != "S256" {
				methodCheck.Status, methodCheck.ErrorMessage = "FAILURE", "code_challenge_method is not S256"
			}
			add(methodCheck)
			if config.cimd {
				check := newCheck("cimd-client-id-used", "ClientIDMetadataDocumentUsage", "Client uses metadata URL as client_id", nil)
				check.Details = map[string]any{"expectedClientId": "https://conformance-test.local/client-metadata.json", "actualClientId": query.Get("client_id")}
				if query.Get("client_id") != "https://conformance-test.local/client-metadata.json" {
					check.Status, check.ErrorMessage = "WARNING", "client did not use URL-based client_id"
				}
				add(check)
			}
			if config.scopeMode != "" {
				check := newCheck(scopeCheckID(config.scopeMode), "ClientScopeSelection", "Client selects scope from advertised source", nil)
				scopes := strings.Fields(query.Get("scope"))
				switch config.scopeMode {
				case "www":
					if !stringSliceContains(scopes, "mcp:basic") {
						check.Status, check.ErrorMessage = "WARNING", "client omitted WWW-Authenticate scope"
					}
				case "prm":
					for _, expected := range []string{"mcp:basic", "mcp:read", "mcp:write"} {
						if !stringSliceContains(scopes, expected) {
							check.Status, check.ErrorMessage = "WARNING", "client did not request all PRM scopes"
							break
						}
					}
				case "omit":
					if strings.TrimSpace(query.Get("scope")) != "" {
						check.Status, check.ErrorMessage = "WARNING", "client sent scope when no scope was advertised"
					}
				}
				check.Details = map[string]any{"requestedScope": query.Get("scope")}
				add(check)
			}
			redirect, err := url.Parse(query.Get("redirect_uri"))
			if err != nil || redirect.Scheme == "" {
				writer.WriteHeader(http.StatusBadRequest)
				return
			}
			params := redirect.Query()
			params.Set("code", "test-auth-code")
			if state := query.Get("state"); state != "" {
				params.Set("state", state)
			}
			switch config.issMode {
			case "not-advertised", "supported-missing":
				// Deliberately omit iss in these official fixtures.
			case "wrong-issuer", "unexpected":
				params.Set("iss", "https://evil.example.com")
			case "normalized":
				params.Set("iss", issuer+"/")
			default:
				params.Set("iss", issuer)
			}
			redirect.RawQuery = params.Encode()
			http.Redirect(writer, request, redirect.String(), http.StatusFound)
		case request.Method == http.MethodPost && request.URL.Path == issuerPath(endpointPrefix, "/token"):
			_ = request.ParseForm()
			add(newCheck("token-request", "TokenRequest", "Client requested access token", nil))
			var dpopThumbprint string
			if config.dpopMode != "" && request.Form.Get("grant_type") == "authorization_code" {
				mu.Lock()
				dpopTokenObserved = true
				mu.Unlock()
				proof, proofErr := validateDPoPProof(request.Header.Get("DPoP"), http.MethodPost, auth.URL+issuerPath(endpointPrefix, "/token"), "")
				if proofErr != nil {
					mu.Lock()
					dpopProofError = proofErr.Error()
					mu.Unlock()
					writeJSON(writer, http.StatusBadRequest, map[string]any{"error": "invalid_dpop_proof"})
					return
				}
				dpopThumbprint = proof.Thumbprint
				if config.dpopMode == "nonce" && proof.Nonce != "conformance-as-dpop-nonce" {
					mu.Lock()
					dpopASChallenge = true
					mu.Unlock()
					writer.Header().Set("DPoP-Nonce", "conformance-as-dpop-nonce")
					writeJSON(writer, http.StatusBadRequest, map[string]any{"error": "use_dpop_nonce"})
					return
				}
				mu.Lock()
				dpopTokenValid = true
				if config.dpopMode == "nonce" {
					dpopASHonored = true
				}
				mu.Unlock()
			}
			if config.preRegistered {
				encoded := strings.TrimPrefix(request.Header.Get("Authorization"), "Basic ")
				decoded, err := base64.StdEncoding.DecodeString(encoded)
				check := newCheck("pre-registration-auth", "PreRegistrationAuthentication", "Client uses pre-registered Basic credentials", nil)
				if err != nil || string(decoded) != "pre-registered-client:pre-registered-secret" {
					check.Status, check.ErrorMessage = "FAILURE", "missing or incorrect pre-registered Basic credentials"
					add(check)
					writeJSON(writer, http.StatusUnauthorized, map[string]any{"error": "invalid_client"})
					return
				}
				add(check)
			}
			if config.tokenAuthMethod != "" {
				actual := "none"
				if strings.HasPrefix(request.Header.Get("Authorization"), "Basic ") {
					actual = "client_secret_basic"
				} else if request.Form.Get("client_secret") != "" {
					actual = "client_secret_post"
				}
				check := newCheck("token-endpoint-auth-method", "TokenEndpointAuthMethod", "Client uses the advertised token endpoint auth method", nil)
				check.Details = map[string]any{"expectedAuthMethod": config.tokenAuthMethod, "actualAuthMethod": actual}
				if actual != config.tokenAuthMethod {
					check.Status, check.ErrorMessage = "FAILURE", "client used "+actual+" instead of "+config.tokenAuthMethod
				}
				if actual == "client_secret_basic" {
					encoded := strings.TrimPrefix(request.Header.Get("Authorization"), "Basic ")
					decoded, err := base64.StdEncoding.DecodeString(encoded)
					if err != nil || !strings.Contains(string(decoded), ":") {
						check.Status, check.ErrorMessage = "FAILURE", "Basic auth credentials are malformed"
					}
				}
				add(check)
			}
			mu.Lock()
			tokenResource = request.Form.Get("resource")
			challenge := codeChallenge
			mu.Unlock()
			if request.Form.Get("grant_type") == "authorization_code" {
				verifier := request.Form.Get("code_verifier")
				verifierCheck := newCheck("pkce-code-verifier-sent", "PKCECodeVerifier", "Client sends code_verifier", nil)
				if verifier == "" {
					verifierCheck.Status, verifierCheck.ErrorMessage = "FAILURE", "missing code_verifier"
				}
				add(verifierCheck)
				sum := sha256.Sum256([]byte(verifier))
				actual := base64.RawURLEncoding.EncodeToString(sum[:])
				matchCheck := newCheck("pkce-verifier-matches-challenge", "PKCEVerifierMatchesChallenge", "Verifier matches S256 challenge", nil)
				if verifier == "" || challenge == "" || actual != challenge {
					matchCheck.Status, matchCheck.ErrorMessage = "FAILURE", "verifier does not match challenge"
				}
				add(matchCheck)
			}
			token := "test-token"
			if config.stepUp || config.retryLimit {
				mu.Lock()
				tokenSerial++
				token = fmt.Sprintf("test-token-%d", tokenSerial)
				tokenScopes[token] = append([]string{}, lastAuthScopes...)
				mu.Unlock()
			}
			if config.dpopMode != "" {
				token = mintDPoPBoundToken(dpopThumbprint)
				mu.Lock()
				boundToken = token
				mu.Unlock()
				writeJSON(writer, http.StatusOK, map[string]any{"access_token": token, "token_type": "DPoP", "expires_in": 3600})
			} else {
				writeJSON(writer, http.StatusOK, map[string]any{"access_token": token, "token_type": "Bearer", "expires_in": 3600})
			}
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer auth.Close()
	protected = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet && request.URL.Path == config.prmPath {
			add(newCheck("prm-pathbased-requested", "PRMPathBasedRequested", "Client requested protected resource metadata", nil))
			resource := protected.URL + "/mcp"
			if config.prmPath == "/.well-known/oauth-protected-resource" {
				resource = protected.URL
			}
			if config.resourceMismatch {
				resource = "https://evil.example.com/mcp"
			}
			mu.Lock()
			prmResource = resource
			mu.Unlock()
			prm := map[string]any{"resource": resource, "authorization_servers": []string{auth.URL + config.routePrefix}}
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
			writeJSON(writer, http.StatusOK, prm)
			return
		}
		if request.Method == http.MethodGet && request.URL.Path == "/.well-known/oauth-protected-resource" && config.trapRoot {
			check := newCheck("prm-priority-order", "PRMPriorityOrder", "Client requested root PRM before path-based PRM", nil)
			check.Status = "FAILURE"
			add(check)
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		if request.Method != http.MethodPost || request.URL.Path != "/mcp" {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		defer request.Body.Close()
		var rpc struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.NewDecoder(request.Body).Decode(&rpc) != nil {
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		lifecycleExempt := version < "2026-07-28" && version != "draft" && (config.stepUp || config.retryLimit) && (rpc.Method == "initialize" || strings.HasPrefix(rpc.Method, "notifications/"))
		if config.dpopMode != "" {
			authorization := request.Header.Get("Authorization")
			if authorization == "" {
				writer.Header().Set("WWW-Authenticate", fmt.Sprintf(`DPoP resource_metadata="%s%s"`, protected.URL, config.prmPath))
				writeJSON(writer, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
				return
			}
			mu.Lock()
			dpopRSAuthenticated = true
			expectedToken := boundToken
			mu.Unlock()
			if !strings.HasPrefix(authorization, "DPoP ") {
				mu.Lock()
				dpopNonDPoPScheme = true
				mu.Unlock()
			}
			presented := strings.TrimPrefix(strings.TrimPrefix(authorization, "DPoP "), "Bearer ")
			proof, proofErr := validateDPoPProof(request.Header.Get("DPoP"), http.MethodPost, protected.URL+"/mcp", presented)
			if proofErr != nil || presented != expectedToken {
				mu.Lock()
				if proofErr != nil {
					dpopProofError = proofErr.Error()
				} else {
					dpopProofError = "access token mismatch"
				}
				mu.Unlock()
			} else {
				mu.Lock()
				if dpopJTIs[proof.JTI] {
					dpopReplay = true
				}
				dpopJTIs[proof.JTI] = true
				mu.Unlock()
				if config.dpopMode == "nonce" && proof.Nonce != "conformance-rs-dpop-nonce" {
					mu.Lock()
					dpopRSChallenge = true
					mu.Unlock()
					writer.Header().Set("WWW-Authenticate", fmt.Sprintf(`DPoP error="use_dpop_nonce", resource_metadata="%s%s"`, protected.URL, config.prmPath))
					writer.Header().Set("DPoP-Nonce", "conformance-rs-dpop-nonce")
					writeJSON(writer, http.StatusUnauthorized, map[string]any{"error": "use_dpop_nonce"})
					return
				}
				if config.dpopMode == "nonce" {
					mu.Lock()
					dpopRSHonored = true
					mu.Unlock()
				}
			}
		} else if !lifecycleExempt && !(config.stepUp || config.retryLimit) && request.Header.Get("Authorization") != "Bearer test-token" {
			challenge := "Bearer"
			if config.inChallenge {
				challenge += fmt.Sprintf(` resource_metadata="%s%s"`, protected.URL, config.prmPath)
			}
			if config.scopeMode == "www" {
				challenge += `, scope="mcp:basic"`
			}
			writer.Header().Set("WWW-Authenticate", challenge)
			writer.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !lifecycleExempt && (config.stepUp || config.retryLimit) {
			token := strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")
			mu.Lock()
			scopes, valid := tokenScopes[token]
			if valid {
				authenticatedRequests++
			}
			count := authenticatedRequests
			mu.Unlock()
			if !valid {
				wanted := "mcp:basic"
				if config.retryLimit {
					wanted = "mcp:admin"
				}
				writer.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer scope="%s", resource_metadata="%s%s"`, wanted, protected.URL, config.prmPath))
				writeJSON(writer, http.StatusUnauthorized, map[string]any{"error": "invalid_token"})
				return
			}
			if config.retryLimit {
				if count > 3 {
					writeJSON(writer, http.StatusGone, map[string]any{"error": "test_complete"})
					return
				}
				writer.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer error="insufficient_scope", scope="mcp:admin", resource_metadata="%s%s"`, protected.URL, config.prmPath))
				writeJSON(writer, http.StatusForbidden, map[string]any{"error": "insufficient_scope"})
				return
			}
			wanted := "mcp:basic"
			if rpc.Method == "tools/call" {
				wanted = "mcp:write"
			}
			if !stringSliceContains(scopes, wanted) {
				writer.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer scope="mcp:write", resource_metadata="%s%s", error="insufficient_scope"`, protected.URL, config.prmPath))
				writeJSON(writer, http.StatusForbidden, map[string]any{"error": "insufficient_scope"})
				return
			}
		}
		if serveAuthFixturePreamble(writer, request, version, rpc.ID, rpc.Method, rpc.Params) {
			return
		}
		if rpc.ID == nil {
			writer.WriteHeader(http.StatusAccepted)
			return
		}
		result := map[string]any{"resultType": "complete"}
		switch rpc.Method {
		case "initialize":
			result["protocolVersion"] = version
			result["serverInfo"] = map[string]string{"name": "auth-prm-pathbased-server", "version": "1.0.0"}
			result["capabilities"] = map[string]any{"tools": map[string]any{}}
		case "server/discover":
			result["supportedVersions"] = []string{version}
			result["capabilities"] = map[string]any{"tools": map[string]any{}}
			result["serverInfo"] = map[string]string{"name": "auth-prm-pathbased-server", "version": "1.0.0"}
			result["ttlMs"], result["cacheScope"] = 0, "private"
		case "tools/list":
			result["tools"] = []map[string]any{{"name": "test-tool", "inputSchema": map[string]any{"type": "object"}}}
			result["ttlMs"], result["cacheScope"] = 0, "private"
		case "tools/call":
			result["content"] = []map[string]string{{"type": "text", "text": "test"}}
		}
		writeJSON(writer, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": result})
	}))
	defer protected.Close()
	driveErr := drive(ctx, protected.URL+"/mcp", auth.URL)
	mu.Lock()
	defer mu.Unlock()
	expected := []string{"authorization-server-metadata", "client-registration", "authorization-request", "token-request"}
	if config.resourceMismatch || config.offlineAccess != "" || config.issMode != "" || config.metadataMismatch {
		expected = nil
	}
	if config.preRegistered || config.cimd {
		expected = []string{"authorization-server-metadata", "authorization-request", "token-request"}
	}
	if config.prmPath == "/.well-known/oauth-protected-resource/mcp" {
		expected = append([]string{"prm-pathbased-requested"}, expected...)
	}
	for _, id := range expected {
		found := false
		for _, check := range checks {
			if check.ID == id {
				found = true
				break
			}
		}
		if !found {
			check := newCheck(id, "ExpectedCheckMissing", "Expected check missing: "+id, nil)
			check.Status, check.ErrorMessage = "FAILURE", "client did not complete OAuth metadata flow"
			checks = append(checks, check)
		}
	}
	if config.resourceMismatch {
		check := newCheck("resource-mismatch-rejected", "ClientRejectsMismatchedResource", "Client rejects PRM resource from another origin", nil)
		prmSeen := hasCheckID(checks, "prm-pathbased-requested")
		check.Details = map[string]any{"prmRequested": prmSeen, "authorizationRequestMade": authAttempts > 0, "prmResource": "https://evil.example.com/mcp"}
		if !prmSeen {
			check.Status, check.ErrorMessage = "FAILURE", "Not testable: client did not request PRM"
			check.Details["untestable"] = true
		} else if authAttempts > 0 {
			check.Status, check.ErrorMessage = "FAILURE", "client proceeded with authorization after mismatched PRM"
		}
		checks = append(checks, check)
	} else if config.offlineAccess == "" && config.issMode == "" && !config.metadataMismatch && config.dpopMode == "" {
		checks = append(checks, authResourceParameterChecks(authorizationResource, tokenResource, prmResource)...)
	}
	if config.issMode != "" {
		id := issuerCheckID(config.issMode)
		check := newCheck(id, "ClientValidatesISS", "Client validates issuer in authorization response", nil)
		metadataSeen := hasCheckID(checks, "authorization-server-metadata")
		authReached := authAttempts > 0
		tokenSent := hasCheckID(checks, "token-request")
		check.Details = map[string]any{"metadataRequested": metadataSeen, "authReached": authReached, "tokenRequestMade": tokenSent}
		positive := config.issMode == "supported" || config.issMode == "not-advertised"
		if positive && !tokenSent {
			check.Status, check.ErrorMessage = "FAILURE", "client did not proceed to token exchange"
		} else if !positive && (!metadataSeen || !authReached) {
			check.Status, check.ErrorMessage = "FAILURE", "Not testable: client did not retrieve metadata or reach authorization endpoint"
			check.Details["untestable"] = true
		} else if !positive && tokenSent {
			check.Status, check.ErrorMessage = "FAILURE", "client sent code to token endpoint despite invalid iss"
		}
		checks = append(checks, check)
	}
	if config.metadataMismatch {
		check := newCheck("sep-2468-client-validate-metadata-issuer", "ClientValidatesMetadataIssuer", "Client rejects metadata whose issuer differs from well-known URL issuer", nil)
		metadataSeen := hasCheckID(checks, "authorization-server-metadata")
		endpointsUsed := hasCheckID(checks, "client-registration") || hasCheckID(checks, "authorization-request") || hasCheckID(checks, "token-request")
		check.Details = map[string]any{"metadataRequested": metadataSeen, "metadataEndpointsUsed": endpointsUsed, "expectedIssuer": auth.URL, "metadataIssuer": "https://attacker.example.com"}
		if !metadataSeen {
			check.Status, check.ErrorMessage = "FAILURE", "Not testable: client did not retrieve authorization server metadata"
			check.Details["untestable"] = true
		} else if endpointsUsed {
			check.Status, check.ErrorMessage = "FAILURE", "client used endpoints from mismatched metadata"
		}
		checks = append(checks, check)
	}
	if config.offlineAccess != "" {
		id := "sep-2207-offline-access-requested"
		if config.offlineAccess == "unsupported" {
			id = "sep-2207-offline-access-not-requested"
		}
		if !hasCheckID(checks, id) {
			check := newCheck(id, "ClientOfflineAccess", "Client did not complete authorization flow", nil)
			check.Status, check.ErrorMessage = "FAILURE", "authorization request missing"
			checks = append(checks, check)
		}
		if config.offlineAccess == "supported" && !grantTypesChecked {
			check := newCheck("sep-2207-client-metadata-grant-types", "ClientMetadataGrantTypes", "Client metadata grant types could not be inspected", nil)
			check.Status = "INFO"
			check.Details = map[string]any{"registrationMethod": "unknown"}
			checks = append(checks, check)
		}
	}
	if config.stepUp {
		for _, id := range []string{"scope-step-up-initial", "scope-step-up-escalation"} {
			if !hasCheckID(checks, id) {
				check := newCheck(id, id, "Client did not complete scope step-up", nil)
				check.Status, check.ErrorMessage = "FAILURE", "authorization request missing"
				checks = append(checks, check)
			}
		}
		if version >= "2026-07-28" && !hasCheckID(checks, "sep-2350-scope-union-on-reauth") {
			check := newCheck("sep-2350-scope-union-on-reauth", "ClientScopeUnion", "Client retains prior scope on reauthorization", nil)
			check.Status, check.ErrorMessage = "FAILURE", "second authorization request missing"
			checks = append(checks, check)
		}
	}
	if config.retryLimit {
		check := newCheck("scope-retry-limit", "ClientRetryLimit", "Client limits authorization retries to three", nil)
		if authAttempts == 0 || authAttempts > 3 {
			check.Status, check.ErrorMessage = "FAILURE", fmt.Sprintf("authorization attempts: %d", authAttempts)
		}
		check.Details = map[string]any{"authorizationAttempts": authAttempts, "maxAllowed": 3}
		checks = append(checks, check)
	}
	if config.cimd || config.scopeMode != "" || config.tokenAuthMethod != "" || config.preRegistered {
		id := "cimd-client-id-used"
		if config.scopeMode != "" {
			id = scopeCheckID(config.scopeMode)
		} else if config.tokenAuthMethod != "" {
			id = "token-endpoint-auth-method"
		} else if config.preRegistered {
			id = "pre-registration-auth"
		}
		found := false
		for _, check := range checks {
			if check.ID == id {
				found = true
				break
			}
		}
		if !found {
			check := newCheck(id, "ExpectedCheckMissing", "Client did not reach authorization request", nil)
			check.Status, check.ErrorMessage = "FAILURE", "scope or CIMD behavior was not observed"
			checks = append(checks, check)
		}
	}
	if config.dpopMode != "" {
		dpopCheck := func(id, name, description string, pass bool, message string) {
			check := newCheck(id, name, description, nil)
			if !pass {
				check.Status, check.ErrorMessage = "FAILURE", message
			}
			checks = append(checks, check)
		}
		dpopCheck("sep-1932-client-token-request-proof", "DpopTokenRequestProof", "Token request carries a valid DPoP proof", dpopTokenObserved && dpopTokenValid && dpopProofError == "", "no valid DPoP token-request proof: "+dpopProofError)
		dpopCheck("sep-1932-client-dpop-auth-scheme", "DpopAuthScheme", "Access token is presented using DPoP scheme", dpopRSAuthenticated && !dpopNonDPoPScheme, "client did not present token using DPoP scheme")
		dpopCheck("sep-1932-client-fresh-proof", "DpopFreshProof", "MCP requests carry valid fresh DPoP proofs", dpopRSAuthenticated && dpopProofError == "" && !dpopReplay && len(dpopJTIs) > 0, "missing, malformed or reused DPoP proof: "+dpopProofError)
		if config.dpopMode == "nonce" {
			dpopCheck("sep-1932-client-as-nonce", "DpopAsNonce", "Client honors authorization server DPoP nonce", dpopASChallenge && dpopASHonored, "AS nonce challenge was not honored")
			dpopCheck("sep-1932-client-rs-nonce", "DpopRsNonce", "Client honors MCP server DPoP nonce", dpopRSChallenge && dpopRSHonored, "RS nonce challenge was not honored")
		}
	}
	if driveErr != nil && len(checks) > 0 {
		if checks[0].Details == nil {
			checks[0].Details = map[string]any{}
		}
		checks[0].Details["processError"] = driveErr.Error()
	}
	return checks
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
